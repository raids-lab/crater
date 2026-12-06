// Package podlogs defines the line encoding shared by the Pod log viewers.
package podlogs

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
)

// Stream sends newline-delimited base64 records from an open Kubernetes log stream.
func Stream(ctx context.Context, writer http.ResponseWriter, stream io.Reader) error {
	writer.Header().Set("Content-Type", "application/octet-stream")
	writer.Header().Set("Cache-Control", "no-cache")
	controller := http.NewResponseController(writer)
	if err := controller.Flush(); err != nil {
		return err
	}
	reader := bufio.NewReader(stream)
	for ctx.Err() == nil {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			if _, err := io.WriteString(writer, base64.StdEncoding.EncodeToString(line)+"\n"); err != nil {
				return err
			}
			if err := controller.Flush(); err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
	return ctx.Err()
}
