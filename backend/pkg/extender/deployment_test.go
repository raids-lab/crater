package extender

import (
	"context"
	"errors"
	"testing"
	"time"

	. "github.com/bytedance/mockey"
	. "github.com/smartystreets/goconvey/convey"
	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/service/workload"
)

func TestJointSnapshot(t *testing.T) {
	PatchConvey("service demand, stale controller UID and reservations", t, func() {
		stubJobNamespace()
		job := newVCJob(jobA, testNamespace, rl("cpu", "2"))
		group := newPodGroup(job, scheduling.PodGroupRunning)
		group.OwnerReferences[0].UID = "old"
		labels := map[string]string{workload.ManagedBy: workload.Managed, workload.Name: "demo", workload.Instance: "123456abcdef",
			workload.User: "7", workload.Account: "1", workload.Queue: publicQueue}
		d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "demo", Namespace: testNamespace, Labels: labels}}
		d.Spec.Replicas = ptr.To(int32(2))
		d.Spec.Template.Spec.Containers = []v1.Container{{Resources: v1.ResourceRequirements{Requests: rl("cpu", "2")}}}
		p := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "old", Namespace: testNamespace, Labels: labels, Finalizers: []string{"hold"},
			DeletionTimestamp: ptr.To(metav1.Now())}, Spec: d.Spec.Template.Spec}
		k := fake.NewClientBuilder().WithScheme(volcanoScheme()).WithObjects(d, p, job, group).Build()
		store := workload.Store{Reader: k, Writer: k, Namespace: testNamespace}
		entry := workload.Reservation{Key: workload.DeploymentKey(d), UserID: testUserID, AccountID: 1, Queue: publicQueue, State: workload.Pending,
			Resources: rl("cpu", "5"), LeaseUntil: time.Now().Add(time.Minute)}
		So(store.Put(t.Context(), &entry), ShouldBeNil)
		entry.Key = workload.JobKey(testNamespace, job.Name, job.UID)
		entry.Resources = rl("cpu", "2")
		So(store.Put(t.Context(), &entry), ShouldBeNil)
		cfg := &model.SchedulerExtenderConfig{SchedulerExtenderEnabled: true}
		server := &Server{reader: k}
		off, err := server.buildSnapshot(t.Context(), &settings{config: cfg})
		So(err, ShouldBeNil)
		So(off.usageByOwner, ShouldBeEmpty)
		cfg.QueueQuotaEnabled = true
		snap, err := server.buildSnapshot(t.Context(), &settings{config: cfg})
		So(err, ShouldBeNil)
		So(snap.byName[jobA].podGroupPhase, ShouldBeEmpty)
		So(cpuOf(snap.usageByOwner[ownerKey{userID: testUserID, queue: publicQueue}]), ShouldEqual, "8")
		stubQuota(map[string]string{"cpu": "8"})
		So(snap.quotaVerdict(snap.byName[jobA], newSessionAccumulator()).Exceeded, ShouldBeFalse)
	})
}

func TestAdmissionFailureAndPlainGroup(t *testing.T) {
	PatchConvey("a failed authoritative admission always rejects", t, func() {
		stubJobNamespace()
		stubQuota(map[string]string{"cpu": "4"})
		s := seededServer(newSnapshot(newView(jobA, rl("cpu", "1"))))
		s.finalAdmission = func(context.Context, *jobView) error { return errors.New("cannot persist reservation") }
		req := vcjobRequest(jobA)
		So(s.decide(t.Context(), req).status, ShouldEqual, voteReject)
		So(s.accumulator.entries, ShouldBeEmpty)
		req.PodGroup.OwnerReferences[0].Kind = "ReplicaSet"
		So(s.decide(t.Context(), req).status, ShouldEqual, voteAbstain)
	})
}
