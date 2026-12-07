package awareness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
)

type deviceRequest struct {
	Driver       string
	Count        int
	DeviceIDs    []string
	Capabilities [][]string
}

type dockerContainer struct {
	ID         string `json:"Id"`
	Name       string
	State      struct{ Running bool }
	Config     struct{ Env []string }
	HostConfig struct {
		Runtime        string
		Privileged     bool
		Devices        []struct{ PathOnHost, PathInContainer, CgroupPermissions string }
		DeviceRequests []deviceRequest
	}
	Mounts []struct{ Source, Destination string }
}

// The client only issues GET requests. Socket mounts themselves do not enforce read-only API access.
func DockerBindings(ctx context.Context, socket string) ([]Binding, int, error) {
	if _, err := os.Stat(socket); err != nil {
		return nil, 0, err
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	get := func(path string, out any) error {
		req, err := http.NewRequestWithContext(ctx, "GET", "http://docker"+path, nil)
		if err != nil {
			return err
		}
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return fmt.Errorf("Docker %s HTTP %d", path, res.StatusCode)
		}
		return json.NewDecoder(res.Body).Decode(out)
	}
	var version struct{ APIVersion string }
	if err := get("/version", &version); err != nil {
		return nil, 0, err
	}
	prefix := "/v" + version.APIVersion
	var list []struct {
		ID string `json:"Id"`
	}
	if err := get(prefix+"/containers/json", &list); err != nil {
		return nil, 0, err
	}
	out := []Binding{}
	var errs []error
	for _, item := range list {
		var c dockerContainer
		if err := get(prefix+"/containers/"+item.ID+"/json", &c); err != nil {
			errs = append(errs, err)
			continue
		}
		if c.State.Running {
			out = append(out, containerBindings(c)...)
		}
	}
	return out, len(list), errors.Join(errs...)
}

func containerBindings(c dockerContainer) []Binding {
	out := []Binding{}
	add := func(resource string, selectors []string, detail string) {
		out = append(out, Binding{Source: "docker", Container: strings.TrimPrefix(c.Name, "/"), ContainerID: c.ID, Resource: resource, Selectors: selectors, DeviceIDs: []string{}, Detail: detail})
	}
	if c.HostConfig.Privileged {
		add("host-devices", []string{"all"}, "privileged container: host device access")
	}
	for _, d := range c.HostConfig.Devices {
		add("device-path", []string{d.PathOnHost}, "HostConfig.Devices")
	}
	for _, r := range c.HostConfig.DeviceRequests {
		resource := r.Driver
		if resource == "" {
			for _, caps := range r.Capabilities {
				for _, cap := range caps {
					if cap == "gpu" {
						resource = "nvidia"
					}
				}
			}
		}
		ids := r.DeviceIDs
		if len(ids) == 0 {
			if r.Count == -1 {
				ids = []string{"all"}
			} else {
				ids = []string{"count:" + strconv.Itoa(r.Count)}
			}
		}
		add(resource, ids, "HostConfig.DeviceRequests")
	}
	for _, m := range c.Mounts {
		if acceleratorMount(m.Source) {
			add("device-path", []string{m.Source}, "Docker Mounts")
		}
	}
	// Environment selectors only express bindings when the matching vendor runtime interprets them.
	for _, e := range c.Config.Env {
		name, value, ok := strings.Cut(e, "=")
		if !ok || value == "" || value == "none" || value == "void" {
			continue
		}
		vendor := ""
		if name == "NVIDIA_VISIBLE_DEVICES" {
			vendor = "nvidia"
		}
		if name == "ASCEND_VISIBLE_DEVICES" {
			vendor = "ascend"
		}
		if vendor == "" {
			continue
		}
		if !strings.Contains(c.HostConfig.Runtime, vendor) {
			continue
		}
		if len(c.HostConfig.DeviceRequests) > 0 && vendor == "nvidia" {
			continue
		}
		add(vendor, strings.Split(value, ","), name+" via runtime "+c.HostConfig.Runtime)
	}
	return out
}

func acceleratorMount(path string) bool {
	if path == "/dev" {
		return true
	}
	for _, prefix := range []string{"/dev/nvidia", "/dev/davinci", "/dev/iluvatar", "/dev/dri", "/dev/mtgpu", "/dev/mxcd", "/dev/nvhost"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}
