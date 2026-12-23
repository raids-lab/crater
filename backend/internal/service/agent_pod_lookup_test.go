//go:build agent

package service

import (
	"encoding/json"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
)

func TestAgentFindJobByPodUsesOwnershipAndRetainedEvents(t *testing.T) {
	db := newAgentDiagnosticTestDB(t)
	created := time.Now().Add(-time.Hour)
	attributes, err := json.Marshal(&batch.Job{
		ObjectMeta: metav1.ObjectMeta{Name: "job-1", Namespace: "test", UID: "job-uid"},
	})
	mustAgentTestNoError(t, err)
	const archivedPod = "job-1-worker-1"
	events, err := json.Marshal([]v1.Event{{
		InvolvedObject: v1.ObjectReference{Kind: "Pod", Namespace: "test", Name: archivedPod, UID: "archived-pod-uid"},
		FirstTimestamp: metav1.NewTime(created.Add(time.Minute)),
	}})
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, db.Exec(
		`UPDATE jobs SET attributes = ?, events = ?, creation_timestamp = ?, completed_timestamp = ?, status = 'Failed',
			resources = ? WHERE job_name = 'job-1'`, string(attributes), string(events), created, created.Add(2*time.Minute),
		`{"nvidia.com/gpu":"2"}`,
	).Error)

	live := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "job-1-worker-0", Namespace: "test",
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: batch.SchemeGroupVersion.String(), Kind: "Job", Name: "job-1", UID: "job-uid", Controller: ptr.To(true),
		}},
	}}
	reused := live.DeepCopy()
	reused.Name = "job-1-worker-2"
	reused.OwnerReferences[0].UID = "different-job-uid"
	diagnostics := NewAgentJobDiagnosticService(db, fake.NewSimpleClientset(live, reused))
	for _, tc := range []struct {
		name       string
		pod        string
		userID     uint
		accountID  uint
		wantSource string
	}{
		{name: "live Pod", pod: live.Name, userID: 1, accountID: 1, wantSource: "live_pod_owner"},
		{name: "archived Pod", pod: archivedPod, userID: 1, accountID: 1, wantSource: "retained_pod_event"},
		{name: "name without evidence", pod: "job-1-worker-3", userID: 1, accountID: 1},
		{name: "different owner UID", pod: reused.Name, userID: 1, accountID: 1},
		{name: "different account", pod: archivedPod, userID: 1, accountID: 2},
		{name: "different user", pod: live.Name, userID: 2, accountID: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := &AgentContextClaims{IdentityScope: AgentIdentityUser, UserID: tc.userID, AccountID: tc.accountID}
			match, err := diagnostics.FindJobByPod(t.Context(), claims, "test", tc.pod)
			mustAgentTestNoError(t, err)
			if match.Source != tc.wantSource {
				t.Fatalf("Pod match source = %q, want %q", match.Source, tc.wantSource)
			}
			if tc.wantSource == "" {
				if match.Status != "not_found" || match.JobName != "" || len(match.Requests) != 0 {
					t.Fatalf("unexpected lookup result: %+v", match)
				}
			} else if match.Status != "resolved" || match.JobName != "job-1" || match.Requests["nvidia.com/gpu"] != "2" {
				t.Fatalf("incorrect matched job or resources: %+v", match)
			}
		})
	}
}
