package inference

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/util"
)

const (
	maxRequestBytes    = 4 << 20
	gatewayConcurrency = 64
	inferenceTimeout   = 10 * time.Minute
	routerEndpoint     = "http://" + RouterService + "." + RouterNamespace + ".svc/v1/chat/completions"
)

// Request usage is independent from Pod resource-time billing. Content and credentials never enter the hook.
type RequestUsage struct {
	RequestID, DeploymentID, RouteID string
	ModelID, UserID, AccountID       uint
	StartedAt                        time.Time
	Duration                         time.Duration
	Status                           int
	Completed                        bool
}
type Gateway struct {
	client *http.Client
	slots  chan struct{}
	finish func(*RequestUsage)
}

func newGateway() *Gateway {
	return &Gateway{
		client: &http.Client{
			Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
				ResponseHeaderTimeout: 2 * time.Minute, IdleConnTimeout: 90 * time.Second, MaxIdleConnsPerHost: gatewayConcurrency},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		slots: make(chan struct{}, gatewayConcurrency),
		finish: func(u *RequestUsage) {
			klog.InfoS(
				"Inference request finished",
				"requestID",
				u.RequestID,
				"deploymentID",
				u.DeploymentID,
				"routeID",
				u.RouteID,
				"modelID",
				u.ModelID,
				"userID",
				u.UserID,
				"accountID",
				u.AccountID,
				"status",
				u.Status,
				"completed",
				u.Completed,
				"duration",
				u.Duration,
			)
		},
	}
}

func (s *Service) Chat(
	ctx context.Context,
	id string,
	token util.JWTMessage,
	body io.Reader,
	accept string,
	writer http.ResponseWriter,
) error {
	obj, err := s.Lookup(ctx, id, &token)
	if err != nil {
		return err
	}
	replicas, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
	if obj.GetDeletionTimestamp() != nil || replicas < 1 {
		return bizerr.Conflict.ResourceStatusError.New("deployment is not accepting inference requests")
	}
	routing, err := kthena.ReadRouting(ctx, s.client, obj)
	if err != nil {
		return bizerr.Internal.K8sServiceError.Wrap(err, "check inference route failed")
	}
	access := buildKthenaAccess(obj, routing)
	if access.RouteName == "" || access.ServerName == "" {
		return bizerr.Conflict.ResourceStatusError.New("deployment route is not ready")
	}
	if err := checkIsolation(ctx, s.kubeClient, s.namespace); err != nil {
		return err
	}
	modelID, _ := strconv.ParseUint(obj.GetAnnotations()[kthena.ModelIDAnnotation], 10, 64)
	usage := &RequestUsage{
		DeploymentID: id,
		RouteID:      access.RouteID,
		ModelID:      uint(modelID),
		UserID:       token.UserID,
		AccountID:    token.AccountID,
	}
	return s.gateway.forward(ctx, usage, access.ModelName, body, accept, writer)
}

func (g *Gateway) forward(
	ctx context.Context,
	usage *RequestUsage,
	displayName string,
	body io.Reader,
	accept string,
	writer http.ResponseWriter,
) error {
	usage.RequestID = uuid.NewString()
	usage.StartedAt = time.Now()
	writer.Header().Set("X-Request-ID", usage.RequestID)
	defer func() { usage.Duration = time.Since(usage.StartedAt); g.finish(usage) }()
	select {
	case g.slots <- struct{}{}:
		defer func() { <-g.slots }()
	default:
		usage.Status = http.StatusTooManyRequests
		return bizerr.RateLimit.TooManyRequests.New("inference gateway is busy")
	}
	raw, err := io.ReadAll(io.LimitReader(body, maxRequestBytes+1))
	if err != nil {
		usage.Status = http.StatusBadRequest
		return bizerr.BadRequest.InvalidRequest.Wrap(err, "read inference request")
	}
	if len(raw) > maxRequestBytes {
		usage.Status = http.StatusRequestEntityTooLarge
		return bizerr.PayloadTooLarge.PayloadTooLarge.New("inference request exceeds 4 MiB")
	}
	payload, err := bindServingModel(raw, displayName, usage.RouteID)
	if err != nil {
		usage.Status = http.StatusBadRequest
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, inferenceTimeout)
	defer cancel()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, routerEndpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	upstream.Header.Set("Content-Type", "application/json")
	upstream.Header.Set("X-Request-ID", usage.RequestID)
	if accept != "" {
		upstream.Header.Set("Accept", accept)
	}
	response, err := g.client.Do(upstream)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			usage.Status = 499
			return ctx.Err()
		}
		var timed net.Error
		if errors.As(err, &timed) && timed.Timeout() {
			usage.Status = http.StatusGatewayTimeout
			return bizerr.GatewayTimeout.GatewayTimeout.Wrap(err, "inference router timed out")
		}
		usage.Status = http.StatusBadGateway
		return bizerr.BadGateway.BadGateway.Wrap(err, "inference router unavailable")
	}
	defer response.Body.Close()
	usage.Status = response.StatusCode
	usage.Completed = forwardKthenaResponse(writer, response) == nil
	// Headers have been sent. A disconnected stream is recorded in the completion hook.
	return nil
}
func bindServingModel(body []byte, modelName, routerModel string) ([]byte, error) {
	if len(bytes.TrimSpace(body)) == 0 || strings.TrimSpace(modelName) == "" {
		return nil, bizerr.BadRequest.InvalidRequest.New("request body and deployment model are required")
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, bizerr.BadRequest.InvalidRequest.New("request body must be valid JSON")
	}
	if payload == nil {
		return nil, bizerr.BadRequest.InvalidRequest.New("request body must be a JSON object")
	}
	var requested string
	if raw, ok := payload["model"]; ok {
		if err := json.Unmarshal(raw, &requested); err != nil {
			return nil, bizerr.BadRequest.ParameterError.New("model must be a string")
		}
	}
	if requested != "" && requested != modelName {
		return nil, bizerr.BadRequest.ParameterError.New("model must match the authorized deployment route")
	}
	payload["model"], _ = json.Marshal(routerModel)
	return json.Marshal(payload)
}

func forwardKthenaResponse(writer http.ResponseWriter, response *http.Response) error {
	for _, name := range []string{"Content-Type", "Cache-Control", "Retry-After"} {
		if value := response.Header.Get(name); value != "" {
			writer.Header().Set(name, value)
		}
	}
	writer.WriteHeader(response.StatusCode)
	const responseBufferSize = 32 * 1024
	buffer := make([]byte, responseBufferSize)
	for {
		n, err := response.Body.Read(buffer)
		if n > 0 {
			if _, writeErr := writer.Write(buffer[:n]); writeErr != nil {
				return writeErr
			}
			if flusher, ok := writer.(http.Flusher); ok {
				flusher.Flush()
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
