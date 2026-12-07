package observer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
)

// APIError retains status without returning Kubernetes response bodies, which
// may contain admission details or user-provided Pod configuration.
type APIError struct {
	Method, Path string
	StatusCode   int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("Kubernetes %s %s: HTTP %d", e.Method, e.Path, e.StatusCode)
}

// Request shares the in-cluster TLS client and rereads rotating SA credentials.
// Callers own resource scope and preconditions; mutations are never retried here.
func (c *ClusterClient) Request(ctx context.Context, method, path, contentType string, body, out any) error {
	var data []byte
	var err error
	if body != nil {
		data, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	token, err := os.ReadFile(c.tokenPath)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+string(token))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return &APIError{method, path, res.StatusCode}
	}
	if out == nil {
		_, err = io.Copy(io.Discard, res.Body)
		return err
	}
	return json.NewDecoder(res.Body).Decode(out)
}
