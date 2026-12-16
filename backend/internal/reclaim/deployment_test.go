package reclaim

import (
	"testing"
	"time"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"

	"github.com/raids-lab/crater/dao/model"
)

const (
	testInstance = "123456abcdef"
	mountRoot    = "shared/Models/Qwen"
)

func registeredDeployment() *apps.Deployment {
	labels := map[string]string{instanceLabel: testInstance, serviceName: "demo", managedLabel: "custom-service",
		"crater.raids.io/account-id": "4", "crater.raids.io/user-id": "7"}
	d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "jobs", Name: "demo", Labels: labels}}
	d.Spec.Replicas = ptr.To(int32(1))
	d.Spec.Template.Spec = v1.PodSpec{
		Volumes:    []v1.Volume{{Name: "data", VolumeSource: v1.VolumeSource{PersistentVolumeClaim: &v1.PersistentVolumeClaimVolumeSource{ClaimName: "main"}}}},
		Containers: []v1.Container{{Name: "main", VolumeMounts: []v1.VolumeMount{{Name: "data", SubPath: mountRoot}}}}}
	return d
}

func TestDeploymentFence(t *testing.T) {
	configureSnapshotTest(t)
	d := registeredDeployment()
	now := time.Now()
	deadline := now.Add(-ambiguityGrace - time.Second)
	use := model.DataReclaimReference{InstanceID: testInstance, ID: "operation", SubmitDeadline: &deadline, BaseResourceVersion: "45"}
	check := func(obj *apps.Deployment, needed, release, confirm bool) {
		t.Helper()
		a, b := decisionForDeployment(&use, obj, needed, now)
		if a != release || b != confirm {
			t.Fatalf("got %t %t, expected %t %t", a, b, release, confirm)
		}
	}
	check(nil, false, false, false)
	d.ResourceVersion = "45"
	check(d, false, false, false)
	d.ResourceVersion = "46"
	check(d, false, true, false)
	check(d, true, false, false)
	use.BaseResourceVersion = ""
	check(d, false, false, false)
	d.Annotations = map[string]string{registrationAnnotation: use.ID}
	check(d, true, false, true)
	d.Labels[instanceLabel] = "recreated"
	check(d, false, false, false)
	expired := Reservation{deadline: deadline}
	if _, _, err := expired.SubmissionContext(t.Context()); err == nil {
		t.Fatal("expired submission accepted")
	}
}

func TestScanDeploymentAndTerminatingPods(t *testing.T) {
	configureSnapshotTest(t)
	d := registeredDeployment()
	old := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: d.Namespace, Name: "old", Labels: d.Labels, DeletionTimestamp: ptr.To(metav1.Now()),
		Finalizers: []string{"wait"}}, Spec: *d.Spec.Template.Spec.DeepCopy()}
	old.Spec.Containers[0].VolumeMounts[0].SubPath = "shared/Datasets/old"
	old.Status.Phase = v1.PodFailed
	zero := d.DeepCopy()
	zero.Name = "zero"
	zero.Spec.Replicas = ptr.To(int32(0))
	zero.Spec.Template.Spec.Containers[0].VolumeMounts[0].SubPath = "shared/Datasets/unused"
	k := fake.NewSimpleClientset(d, old, zero)
	scanned := &snapshot{}
	claims := map[string]claimProjection{"jobs/main": {storageRoot: "sharedfs", claimRoot: "sharedfs"}}
	if err := scanned.scanDeployments(t.Context(), k, "jobs", claims); err != nil {
		t.Fatal(err)
	}
	if err := scanned.scanDeploymentPods(t.Context(), k, "jobs", claims); err != nil {
		t.Fatal(err)
	}
	ref := deploymentRef(d.Namespace, d.Name, testInstance)
	if !scanned.indexFor(ref).overlaps(mountRoot) || !scanned.indexFor(ref).overlaps("shared/Datasets/old") ||
		scanned.paths.overlaps("shared/Datasets/unused") {
		t.Fatal("incorrect deployment snapshot")
	}
	service := &Service{kube: k}
	if err := service.verifyWorkloadPodsStopped(t.Context(), ref); err == nil {
		t.Fatal("terminating Pod ignored")
	}
	ref.InstanceID = "other"
	if podBelongsToWorkload(old, ref) {
		t.Fatal("same-name replacement inherited Pod")
	}
	if _, finished, err := service.getWorkload(t.Context(), ref); err != nil || !finished {
		t.Fatal("old instance still running")
	}
}
