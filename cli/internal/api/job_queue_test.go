package api

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGetJobQueueRequiredFields(t *testing.T) {
	t.Setenv("CRATER_TEST_SANDBOX", "1")
	t.Setenv("CRATER_TEST_SANDBOX_HTTP", "passthrough")

	const observedAt = `"observedAt":"2026-12-05T08:03:00Z"`
	tests := []struct {
		name    string
		data    string
		wantErr string
	}{
		{
			name: "empty jobs and unavailable reasons",
			data: `{` + observedAt + `,"jobs":[],"reasonsAvailable":false}`,
		},
		{
			name:    "missing jobs",
			data:    `{` + observedAt + `,"reasonsAvailable":false}`,
			wantErr: "job queue response is missing jobs",
		},
		{
			name:    "null jobs",
			data:    `{` + observedAt + `,"jobs":null,"reasonsAvailable":false}`,
			wantErr: "job queue response is missing jobs",
		},
		{
			name:    "missing reasonsAvailable",
			data:    `{` + observedAt + `,"jobs":[]}`,
			wantErr: "job queue response is missing reasonsAvailable",
		},
		{
			name:    "null reasonsAvailable",
			data:    `{` + observedAt + `,"jobs":[],"reasonsAvailable":null}`,
			wantErr: "job queue response is missing reasonsAvailable",
		},
		{
			name:    "missing observedAt",
			data:    `{"jobs":[],"reasonsAvailable":false}`,
			wantErr: "job queue response is missing observedAt",
		},
		{
			name:    "null observedAt",
			data:    `{"observedAt":null,"jobs":[],"reasonsAvailable":false}`,
			wantErr: "job queue response is missing observedAt",
		},
		{
			name:    "invalid observedAt",
			data:    `{"observedAt":"bad-time","jobs":[],"reasonsAvailable":false}`,
			wantErr: "platform returned an invalid response",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"code":0,"data":`+tt.data+`}`)
			}))
			t.Cleanup(server.Close)

			snapshot, err := NewClient(server.URL).GetJobQueue(false)
			if tt.wantErr != "" {
				var requestErr *RequestError
				if !errors.As(err, &requestErr) || requestErr.HTTPStatus != http.StatusOK || requestErr.Msg != tt.wantErr {
					t.Fatalf("error = %v, want RequestError with HTTP 200 and message %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wantTime := time.Date(2026, time.December, 5, 8, 3, 0, 0, time.UTC)
			if snapshot.Jobs == nil || len(snapshot.Jobs) != 0 || snapshot.ReasonsAvailable || !snapshot.ObservedAt.Equal(wantTime) {
				t.Fatalf("snapshot = %+v, want observedAt %v, non-nil empty jobs and reasonsAvailable=false", snapshot, wantTime)
			}
		})
	}
}
