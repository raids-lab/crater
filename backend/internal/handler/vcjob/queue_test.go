package vcjob

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/kthena/kthenatest"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service/inference"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/extender"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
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
		return warnings.Synced(), nil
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
	const namespace, uid = "jobs", "held-uid"
	now := time.Now().Truncate(time.Second)
	event := func(name, reason string) *v1.Event {
		return &v1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: name, Namespace: namespace},
			InvolvedObject: v1.ObjectReference{Name: "held", UID: uid, Kind: "Job", APIVersion: "batch.volcano.sh/v1alpha1"},
			Source:         v1.EventSource{Component: extender.EventSource},
			Type:           v1.EventTypeWarning,
			Reason:         reason,
			LastTimestamp:  metav1.NewTime(now),
		}
	}
	first := event("held.1", extender.ReasonQueueQuotaExceeded)
	second := event("held.2", extender.ReasonBlockedByTimedOutJob)
	warnings := extender.NewQueueWarnings(fake.NewSimpleClientset(second, first), namespace)
	startQueueWarnings(t, warnings)
	warning, err := warnings.Latest(uid, "held", now)
	if err != nil || warning == nil || warning.Reason != first.Reason {
		t.Fatalf("latest tied warning = %+v, err %v, want %q", warning, err, first.Reason)
	}
}

func TestQueueReportsWarningForCurrentServingPodGroup(t *testing.T) {
	db := phaseTestDB(t)
	if err := db.Exec("ALTER TABLE jobs ADD COLUMN attributes jsonb").Error; err != nil {
		t.Fatal(err)
	}
	root := kthenatest.Root(t, kthenatest.Request(t))
	group := &scheduling.PodGroup{ObjectMeta: metav1.ObjectMeta{
		Name: root.GetName() + "-0", Namespace: root.GetNamespace(), UID: "current-serving-group",
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(root, kthena.ServingGVK)},
	}}
	current := &v1.Event{
		ObjectMeta: metav1.ObjectMeta{Name: "quota-hold", Namespace: group.Namespace},
		InvolvedObject: v1.ObjectReference{
			Name: group.Name, Namespace: group.Namespace, UID: group.UID,
			Kind: "PodGroup", APIVersion: scheduling.SchemeGroupVersion.String(),
		},
		Source: v1.EventSource{Component: extender.EventSource}, Type: v1.EventTypeWarning,
		Reason: extender.ReasonQueueQuotaExceeded, Message: "per-user queue quota would be exceeded",
		LastTimestamp: metav1.NewTime(time.Now().Add(-time.Second)),
	}
	replaced := current.DeepCopy()
	replaced.Name = "old-timeout-hold"
	replaced.InvolvedObject.UID = "replaced-serving-group"
	replaced.Reason = extender.ReasonBlockedByTimedOutJob
	replaced.LastTimestamp = metav1.Now()
	kube := fake.NewSimpleClientset(current, replaced)
	warnings := extender.NewQueueWarnings(kube, root.GetNamespace())
	startQueueWarnings(t, warnings)
	deployments := inference.New(&inference.Options{
		Client: kthenatest.Client(root, group), KubeClient: kube, Namespace: root.GetNamespace(), QueueWarnings: warnings,
	})
	mgr := &VolcanojobMgr{queueWarnings: warnings, deployments: deployments}
	request := httptest.NewRequest(http.MethodGet, "/queue?include_deployments=true", http.NoBody)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = request
	util.SetJWTContext(c, util.JWTMessage{UserID: 1, AccountID: 2})
	mgr.GetAccountQueue(c)
	var result struct {
		Data QueueSnapshot `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if jobs := result.Data.Jobs; len(jobs) != 1 || jobs[0].Reason != current.Reason || jobs[0].Deployment == nil {
		t.Fatalf("mixed queue returned %s, want the current PodGroup warning", recorder.Body)
	}
}

func TestMixedWorkloadViewsKeepTrainingOnServingFailure(t *testing.T) {
	db := phaseTestDB(t)
	for _, sql := range []string{
		"ALTER TABLE jobs ADD COLUMN attributes jsonb",
		"INSERT INTO users (id,name,nickname) VALUES (1,'owner','Owner')",
		"INSERT INTO accounts (id,name,nickname) VALUES (2,'account','Account')",
		`INSERT INTO jobs (id, status, user_id, account_id, job_type, name, job_name, creation_timestamp)
			VALUES (1,'Pending',1,2,'custom','training-pending','training-pending',CURRENT_TIMESTAMP),
			       (2,'Running',1,2,'custom','training-running','training-running',CURRENT_TIMESTAMP)`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	root := kthenatest.Root(t, kthenatest.Request(t))
	reader := interceptor.NewClient(kthenatest.Client(root), interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if _, isGroupList := list.(*scheduling.PodGroupList); isGroupList {
				return bizerr.Internal.K8sServiceError.New("PodGroup observation unavailable")
			}
			return c.List(ctx, list, opts...)
		},
	})
	warnings := extender.NewQueueWarnings(fake.NewSimpleClientset(), "jobs")
	mgr := &VolcanojobMgr{deployments: inference.New(&inference.Options{Client: reader, Namespace: "jobs"}), queueWarnings: warnings}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 1, AccountID: 2})
	})
	router.GET("/queue", mgr.GetAccountQueue)
	router.GET("/jobs", mgr.GetAllJobsInDays)
	router.GET("/facets", mgr.GetAllJobFacets)
	router.GET("/counts", mgr.GetActiveJobCounts)
	for endpoint, fragments := range map[string][]string{
		"/queue":  {`"jobName":"training-pending"`},
		"/jobs":   {`"total":2`, `"jobName":"training-running"`},
		"/facets": {`"facets"`, `"value":"custom"`},
		"/counts": {`"running":1`, `"waiting":1`, `"activeUsers":1`},
	} {
		if endpoint == "/facets" && db.Name() != phaseTestPostgresDialect {
			continue
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet,
			endpoint+"?include_deployments=true", http.NoBody))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s returned %d: %s", endpoint, recorder.Code, recorder.Body)
		}
		for _, expected := range append(fragments, `"deploymentsUnavailable":true`) {
			if !strings.Contains(recorder.Body.String(), expected) {
				t.Errorf("%s missing %s: %s", endpoint, expected, recorder.Body)
			}
		}
	}
}
