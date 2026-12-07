package awareness

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	podresources "k8s.io/kubelet/pkg/apis/podresources/v1"
)

// PodResources reports actual kubelet assignments, independently of Pod requests.
func KubeletBindings(ctx context.Context, socket string) ([]Binding, error) {
	conn, err := grpc.NewClient("unix://"+socket, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	response, err := podresources.NewPodResourcesListerClient(conn).List(ctx, &podresources.ListPodResourcesRequest{})
	if err != nil {
		return nil, err
	}
	out := []Binding{}
	for _, p := range response.PodResources {
		for _, c := range p.Containers {
			for _, d := range c.Devices {
				out = append(out, Binding{Source: "kubelet", Namespace: p.Namespace, Pod: p.Name, Container: c.Name, Resource: d.ResourceName, Selectors: d.DeviceIds, DeviceIDs: []string{}})
			}
			for _, d := range c.DynamicResources {
				for _, r := range d.ClaimResources {
					ids := []string{}
					for _, id := range r.CdiDevices {
						ids = append(ids, id.Name)
					}
					out = append(out, Binding{Source: "kubelet-dra", Namespace: p.Namespace, Pod: p.Name, Container: c.Name, Resource: d.ClaimNamespace + "/" + d.ClaimName, Selectors: ids, DeviceIDs: []string{}, Detail: "CDI identities from PodResources"})
				}
			}
		}
	}
	return out, nil
}

type Exporter struct {
	Vendor    string `json:"vendor"`
	Namespace string `json:"namespace"`
	Selector  string `json:"selector"`
	Port      int    `json:"port"`
}

type ClusterClient struct {
	client          *http.Client
	base, tokenPath string
}

func NewClusterClient() (*ClusterClient, error) {
	const dir = "/var/run/secrets/kubernetes.io/serviceaccount/"
	ca, err := os.ReadFile(dir + "ca.crt")
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, fmt.Errorf("invalid service account CA")
	}
	return &ClusterClient{client: &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}, base: "https://" + os.Getenv("KUBERNETES_SERVICE_HOST") + ":" + os.Getenv("KUBERNETES_SERVICE_PORT"), tokenPath: dir + "token"}, nil
}

func (c *ClusterClient) ExporterURL(ctx context.Context, node string, e Exporter) (string, error) {
	q := url.Values{"fieldSelector": {"spec.nodeName=" + node}, "labelSelector": {e.Selector}}
	req, err := http.NewRequestWithContext(ctx, "GET", c.base+"/api/v1/namespaces/"+e.Namespace+"/pods?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	token, err := os.ReadFile(c.tokenPath)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+string(token))
	res, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("exporter discovery HTTP %d", res.StatusCode)
	}
	var list struct {
		Items []struct {
			Status struct {
				Phase, PodIP string
				Conditions   []struct{ Type, Status string }
			}
		}
	}
	if err = json.NewDecoder(res.Body).Decode(&list); err != nil {
		return "", err
	}
	endpoints := []string{}
	for _, p := range list.Items {
		if p.Status.Phase != "Running" || p.Status.PodIP == "" {
			continue
		}
		for _, c := range p.Status.Conditions {
			if c.Type == "Ready" && c.Status == "True" {
				endpoints = append(endpoints, fmt.Sprintf("http://%s:%d/metrics", p.Status.PodIP, e.Port))
				break
			}
		}
	}
	if len(endpoints) != 1 {
		return "", fmt.Errorf("expected one ready %s exporter on %s, found %d", e.Vendor, node, len(endpoints))
	}
	return endpoints[0], nil
}
