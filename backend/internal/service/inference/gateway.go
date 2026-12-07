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
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/util"
)

const (
	maxRequestBytes      = 4 << 20
	gatewayConcurrency   = 64
	inferenceTimeout     = 10 * time.Minute
	requestReadTimeout   = 30 * time.Second
	responseWriteTimeout = 30 * time.Second
	routerEndpoint       = "http://" + RouterService + "." + RouterNamespace + ".svc/v1/chat/completions"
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
	client       *http.Client
	slots        chan struct{}
	readTimeout  time.Duration
	writeTimeout time.Duration
	finish       func(*RequestUsage)
}

func newGateway() *Gateway {
	return &Gateway{
		client: &http.Client{
			Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
				ResponseHeaderTimeout: 2 * time.Minute, IdleConnTimeout: 90 * time.Second, MaxIdleConnsPerHost: gatewayConcurrency},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		slots:        make(chan struct{}, gatewayConcurrency),
		readTimeout:  requestReadTimeout,
		writeTimeout: responseWriteTimeout,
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
	checkCtx, cancel := context.WithTimeout(ctx, requestReadTimeout)
	defer cancel()
	obj, err := s.lookupCallable(checkCtx, id, token)
	if err != nil {
		return err
	}
	response, err := inferenceServiceSummary(obj)
	if err != nil {
		return bizerr.Conflict.ResourceStatusError.Wrap(err, "deployment configuration is invalid")
	}
	if response.Phase != kthenaPhaseReady {
		return bizerr.Conflict.ResourceStatusError.New("deployment is not accepting inference requests")
	}
	pods, err := kthena.DeploymentPods(checkCtx, s.kubeClient, obj)
	if err != nil {
		return bizerr.Internal.K8sServiceError.Wrap(err, "check deployment Pods failed")
	}
	routing, err := kthena.ReadRouting(checkCtx, s.reader(), obj)
	if err != nil {
		return bizerr.Internal.K8sServiceError.Wrap(err, "check inference route failed")
	}
	for i := range pods {
		response.RuntimePods = append(response.RuntimePods, kthenaRuntimePodFromPod(&pods[i]))
	}
	response.Access = buildKthenaAccess(obj, routing)
	applyServingObservation(response)
	if response.Phase != kthenaPhaseReady {
		return bizerr.Conflict.ResourceStatusError.New("deployment is not ready for inference")
	}
	if err := checkIsolation(checkCtx, s.kubeClient, s.namespace); err != nil {
		return err
	}
	cancel()
	access := response.Access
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
	ctx, cancel := context.WithTimeout(ctx, inferenceTimeout)
	defer cancel()
	controller := http.NewResponseController(writer)
	raw, err := readGatewayBody(ctx, controller, body, g.readTimeout)
	if err != nil {
		var timed net.Error
		if errors.As(err, &timed) && timed.Timeout() {
			usage.Status = http.StatusRequestTimeout
			return bizerr.RequestTimeout.RequestTimeout.Wrap(err, "timed out reading inference request body")
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			usage.Status = 499
			return ctx.Err()
		}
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
	usage.Completed = forwardKthenaResponse(ctx, writer, response, g.writeTimeout) == nil
	// Headers have been sent. A disconnected stream is recorded in the completion hook.
	return nil
}

func readGatewayBody(ctx context.Context, controller *http.ResponseController, body io.Reader, timeout time.Duration) ([]byte, error) {
	err := controller.SetReadDeadline(inferenceIODeadline(ctx, timeout))
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(body, maxRequestBytes+1))
	if err != nil || len(raw) > maxRequestBytes {
		// Preserve the deadline if net/http drains the unread tail while sending an error.
		return raw, err
	}
	err = controller.SetReadDeadline(time.Time{})
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		return nil, err
	}
	return raw, nil
}

func inferenceIODeadline(ctx context.Context, timeout time.Duration) time.Time {
	deadline := time.Now().Add(timeout)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		return limit
	}
	return deadline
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

func forwardKthenaResponse(ctx context.Context, writer http.ResponseWriter, response *http.Response, timeout time.Duration) error {
	for _, name := range []string{"Content-Type", "Cache-Control", "Retry-After"} {
		if value := response.Header.Get(name); value != "" {
			writer.Header().Set(name, value)
		}
	}
	writer.WriteHeader(response.StatusCode)
	controller := http.NewResponseController(writer)
	// Gin's Flush method drops the network error. Use the underlying writer after Gin commits the headers.
	flusher := controller
	if wrapped, ok := writer.(interface{ Unwrap() http.ResponseWriter }); ok {
		flusher = http.NewResponseController(wrapped.Unwrap())
	}
	const responseBufferSize = 32 * 1024
	buffer := make([]byte, responseBufferSize)
	for {
		n, err := response.Body.Read(buffer)
		if n > 0 {
			if deadlineErr := controller.SetWriteDeadline(inferenceIODeadline(ctx, timeout)); deadlineErr != nil &&
				!errors.Is(deadlineErr, http.ErrNotSupported) {
				return deadlineErr
			}
			if _, writeErr := writer.Write(buffer[:n]); writeErr != nil {
				return writeErr
			}
			if flushErr := flusher.Flush(); flushErr != nil && !errors.Is(flushErr, http.ErrNotSupported) {
				return flushErr
			}
			// The upstream can pause between chunks of a healthy SSE stream.
			if deadlineErr := controller.SetWriteDeadline(time.Time{}); deadlineErr != nil &&
				!errors.Is(deadlineErr, http.ErrNotSupported) {
				return deadlineErr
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
