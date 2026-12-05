package job_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/raids-lab/crater/cli/internal/snaptest"
)

func newJobQueueSnapshotServer(t *testing.T) *httptest.Server {
	t.Helper()
	const olderJob = `{"name":"train","jobName":"vcjob-alice-train","jobType":"custom","accountId":1,"account":"Public","userInfo":{"username":"alice","nickname":"Alice"},"resources":{"cpu":"2","memory":"4Gi"},"createdAt":"2026-12-05T08:00:00Z","phase":"Pending","reason":"QueueQuotaExceeded"}`
	const myJob = `{"name":"notebook","jobName":"vcjob-bob-notebook","jobType":"jupyter","accountId":1,"account":"Public","userInfo":{"username":"bob","nickname":"Bob"},"resources":{"cpu":"1"},"createdAt":"2026-12-05T08:01:30Z","phase":"Inqueue"}`
	const projectJob = `{"name":"ddp","jobName":"vcjob-carol-ddp","jobType":"pytorch","accountId":7,"account":"Project","userInfo":{"username":"carol","nickname":"Carol"},"resources":{"nvidia.com/gpu":"2"},"createdAt":"2026-12-05T08:02:55Z","phase":"Init"}`
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("queue request used %s, want GET", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		jobs := []json.RawMessage{json.RawMessage(olderJob), json.RawMessage(myJob)}
		reasonsAvailable := true
		switch {
		case r.URL.Path == "/api/v1/vcjobs/queue" && r.URL.RawQuery == "mine=true":
			jobs = jobs[1:]
		case r.URL.Path == "/api/v1/vcjobs/queue" && r.URL.RawQuery == "":
		case r.URL.Path == "/api/v1/admin/vcjobs/queue" && r.URL.RawQuery == "":
			jobs = append(jobs, json.RawMessage(projectJob))
			reasonsAvailable = false
		default:
			t.Errorf("unexpected queue URL: %s", r.URL)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"observedAt": "2026-12-05T08:03:00Z", "reasonsAvailable": reasonsAvailable, "jobs": jobs,
			},
		}); err != nil {
			t.Errorf("write queue response: %v", err)
		}
	}))
}

func TestJobQueueSnapshots(t *testing.T) {
	cases := []snaptest.Case{
		{ID: "01-current-account-table", Args: []string{"job", "queue", "--no-interactive"}},
		{ID: "02-mine-json", Args: []string{"job", "queue", "--mine", "--json"}},
		{ID: "03-admin-all-table", Args: []string{"admin", "job", "queue", "--no-interactive"}},
		{ID: "04-admin-account-json", Args: []string{"admin", "job", "queue", "--account", "7", "--json"}},
		{ID: "05-admin-empty-json", Args: []string{"admin", "job", "queue", "--account", "999", "--json"}},
		{ID: "06-admin-empty-table", Args: []string{"admin", "job", "queue", "--account", "999", "--no-interactive"}},
		{ID: "07-extra-arg-json", Args: []string{"job", "queue", "extra", "--json"}},
		{ID: "08-admin-invalid-account-json", Args: []string{"admin", "job", "queue", "--account", "invalid", "--json"}},
	}
	server := newJobQueueSnapshotServer(t)
	defer server.Close()
	bin := snaptest.CraterExecutable(t)
	update := os.Getenv("UPDATE_SNAPSHOTS") == "1" || os.Getenv("UPDATE_SNAPSHOTS") == "true"
	for _, lang := range []string{"en", "zh-CN"} {
		t.Run(lang, func(t *testing.T) {
			env := append(snaptest.EnvMinimal(t.TempDir(), lang),
				"CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			results := runJobCases(t, bin, env, cases)
			path := snaptest.GoldenFileT(t, "job", "queue", lang)
			if err := snaptest.MatchOrUpdateGolden(path, lang, cases, results, update); err != nil {
				t.Fatal(err)
			}
		})
	}
}
