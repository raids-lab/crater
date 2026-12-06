package vcjob

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/extender"
)

func TestQueueSnapshotScopesAndStages(t *testing.T) {
	db := phaseTestDB(t)
	for _, statement := range []string{
		"ALTER TABLE jobs ADD COLUMN attributes jsonb",
		"INSERT INTO accounts (id, name, nickname) VALUES (10,'q-test','Lab'),(20,'other','Other')",
		"INSERT INTO users (id,name,nickname) VALUES (1,'self','Self'),(2,'peer','Peer')",
		`INSERT INTO jobs (id, account_id, user_id, name, job_name, job_type, status, pod_group_phase, creation_timestamp) VALUES
		(1,10,2,'Old','old','pytorch','Pending','Pending','2024-02-01'),
		(2,10,1,'Queued','queued','jupyter','Pending','Inqueue','2024-02-02'),
		(3,10,1,'Starting','starting','custom','Pending','Running','2024-02-03'),
		(4,20,1,'Other','other','custom','','','2024-02-01'),
		(5,10,1,'Aux','aux','tensorboard','Pending','Pending','2024-02-01'),
		(6,10,2,'Legacy','legacy','custom','Prequeue','','2024-02-04'),
		(7,10,1,'New','new','custom','','','2024-02-04'),
		(8,10,1,'Running','running','custom','Running','Running','2024-02-01'),
		(9,10,1,'Deleted','deleted','custom','Pending','Inqueue','2024-02-01')`,
		"UPDATE jobs SET deleted_at='2024-02-02' WHERE id=9",
		`UPDATE jobs SET attributes='{"metadata":{"uid":"old-uid"}}', resources='{"cpu":"4"}' WHERE id=1`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	kubeClient := fake.NewSimpleClientset(&v1.Event{
		ObjectMeta:     metav1.ObjectMeta{Namespace: "jobs", Name: "old.1"},
		InvolvedObject: v1.ObjectReference{UID: "old-uid", Name: "old", Kind: "Job", APIVersion: "batch.volcano.sh/v1alpha1"},
		Source:         v1.EventSource{Component: extender.EventSource},
		Type:           v1.EventTypeWarning,
		Reason:         extender.ReasonQueueQuotaExceeded,
		LastTimestamp:  metav1.Now(),
	})
	warnings := extender.NewQueueWarnings(kubeClient, "jobs")
	mgr := &VolcanojobMgr{kubeClient: kubeClient, queueWarnings: warnings}
	if snapshot := getQueueSnapshot(t, mgr, "", false); snapshot.ReasonsAvailable || len(snapshot.Jobs) != 4 {
		t.Fatalf("unsynced cache should return the account's jobs with reasons unavailable, got %+v", snapshot)
	}
	if len(kubeClient.Actions()) != 0 {
		t.Fatal("queue request contacted Kubernetes before the informer started")
	}
	startQueueWarnings(t, warnings)
	t.Run("concurrent queue requests", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			query string
			admin bool
			want  []string
		}{
			{"account", "?accountId=20", false, []string{"old", "queued", "legacy", "new"}},
			{"mine", "?mine=true", false, []string{"queued", "new"}},
			{"admin", "", true, []string{"old", "other", "queued", "legacy", "new"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				assertQueueSnapshot(t, getQueueSnapshot(t, mgr, tc.query, tc.admin), tc.want)
			})
		}
	})
	lists := 0
	for _, action := range kubeClient.Actions() {
		if action.Matches("list", "events") {
			lists++
		}
	}
	if lists != 1 {
		t.Fatalf("got %d Event lists, want only the informer bootstrap list", lists)
	}
}

func assertQueueSnapshot(t *testing.T, snapshot QueueSnapshot, expectedNames []string) {
	t.Helper()
	if !snapshot.ReasonsAvailable {
		t.Fatal("synced cache should provide reasons")
	}
	var names []string
	for i := range snapshot.Jobs {
		job := &snapshot.Jobs[i]
		names = append(names, job.JobName)
		if job.JobName == "old" {
			resources := job.Resources.Data()
			if job.Account != "Lab" || job.UserInfo.Username != "peer" || resources.Cpu().String() != "4" {
				t.Fatalf("wrong projection: %+v", job)
			}
			if job.Reason != extender.ReasonQueueQuotaExceeded {
				t.Fatalf("old job reason = %q, want %q", job.Reason, extender.ReasonQueueQuotaExceeded)
			}
		}
	}
	if !reflect.DeepEqual(names, expectedNames) {
		t.Fatalf("got %v, want %v", names, expectedNames)
	}
}

func getQueueSnapshot(t *testing.T, mgr *VolcanojobMgr, filter string, admin bool) QueueSnapshot {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/queue"+filter, http.NoBody)
	util.SetJWTContext(c, util.JWTMessage{AccountID: 10, UserID: 1})
	if admin {
		mgr.GetAdminQueue(c)
	} else {
		mgr.GetAccountQueue(c)
	}
	if w.Code != http.StatusOK {
		t.Fatalf("response %d: %s", w.Code, w.Body.String())
	}
	var result resputil.Response[QueueSnapshot]
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result.Data
}

func startQueueWarnings(t *testing.T, warnings *extender.QueueWarnings) {
	t.Helper()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := warnings.Start(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { <-stopped })
	if err := wait.PollUntilContextTimeout(t.Context(), time.Millisecond, 3*time.Second, true, func(context.Context) (bool, error) {
		_, err := warnings.ByJobUID("probe")
		return err == nil, nil
	}); err != nil {
		t.Fatalf("queue warnings informer did not sync: %v", err)
	}
}

func TestQueueReasonsUseLatestFreshEventForWaitingUID(t *testing.T) {
	const ns = "jobs"
	now := time.Now()
	event := func(uid, reason string, when time.Time) *v1.Event {
		return &v1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: uid + reason, Namespace: ns},
			InvolvedObject: v1.ObjectReference{Name: "held", UID: types.UID(uid), Kind: "Job", APIVersion: "batch.volcano.sh/v1alpha1"},
			Source:         v1.EventSource{Component: extender.EventSource}, Type: v1.EventTypeWarning, Reason: reason, LastTimestamp: metav1.NewTime(when),
		}
	}
	stale := event("stale", extender.ReasonQueueQuotaExceeded, now.Add(-time.Hour))
	latest := event("current", extender.ReasonQueueQuotaExceeded, now.Add(-9*time.Minute))
	latest.Series = &v1.EventSeries{LastObservedTime: metav1.NewMicroTime(now)}
	wrongName := event("current", extender.ReasonExceedsQueueCapability, now)
	wrongName.InvolvedObject.Name = "different"
	kubeClient := fake.NewSimpleClientset(stale, latest, wrongName, event("current", extender.ReasonBlockedByTimedOutJob, now.Add(-time.Minute)), event("previous", extender.ReasonExceedsQueueCapability, now))
	warnings := extender.NewQueueWarnings(kubeClient, ns)
	startQueueWarnings(t, warnings)
	mgr := &VolcanojobMgr{queueWarnings: warnings}
	rows := []QueueJob{
		{JobUID: "current", JobName: "held", Phase: "Pending"},
		{JobUID: "stale", JobName: "held", Phase: "Init"},
		{JobUID: "previous", JobName: "held", Phase: "Inqueue"},
		{JobUID: "unrelated", JobName: "held", Phase: "Pending"},
	}
	if !mgr.addQueueReasons(rows, now) {
		t.Fatal("queue reasons unavailable after informer sync")
	}
	for i, j := range rows {
		if (i == 0 && j.Reason != extender.ReasonQueueQuotaExceeded) || (i != 0 && j.Reason != "") {
			t.Fatalf("unexpected reason on row %d: %q", i, j.Reason)
		}
	}
}

func TestQueueReasonsKeepStableOrderForTiedWarnings(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	event := func(name, reason string) *v1.Event {
		return &v1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: name},
			InvolvedObject: v1.ObjectReference{Name: "held"},
			Reason:         reason,
			LastTimestamp:  metav1.NewTime(now),
		}
	}
	first := event("held.1", extender.ReasonQueueQuotaExceeded)
	second := event("held.2", extender.ReasonBlockedByTimedOutJob)
	for _, events := range [][]*v1.Event{{first, second}, {second, first}} {
		if got := latestQueueReason(events, "held", now); got != first.Reason {
			t.Fatalf("latestQueueReason for equal timestamps = %q, want %q", got, first.Reason)
		}
	}
}
