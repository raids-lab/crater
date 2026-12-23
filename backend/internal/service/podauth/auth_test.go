package podauth

import (
	"testing"

	apps "k8s.io/api/apps/v1"
	batch "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	vc "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/crclient"
	"github.com/raids-lab/crater/pkg/packer"
)

func object(name string, owners ...metav1.OwnerReference) metav1.ObjectMeta {
	return metav1.ObjectMeta{Namespace: config.GetConfig().Namespaces.Job, Name: name, UID: types.UID(name + "-uid"), OwnerReferences: owners}
}

func podClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	s := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{apps.AddToScheme, batch.AddToScheme, v1.AddToScheme, vc.AddToScheme, scheduling.AddToScheme} {
		if err := add(s); err != nil {
			t.Fatal(err)
		}
	}
	return fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
}

func TestPermissionMatrix(t *testing.T) {
	dep := &apps.Deployment{ObjectMeta: object("deploy")}
	dep.Labels = map[string]string{workload.User: "7", workload.Account: "4", workload.ManagedBy: workload.Managed}
	rs := &apps.ReplicaSet{ObjectMeta: object("rs", *metav1.NewControllerRef(dep, apps.SchemeGroupVersion.WithKind("Deployment")))}
	service := &v1.Pod{ObjectMeta: object("service", *metav1.NewControllerRef(rs, apps.SchemeGroupVersion.WithKind("ReplicaSet")))}
	job := &vc.Job{ObjectMeta: object("batch")}
	job.Labels = map[string]string{crclient.LalbeKeyTaskAccount: "team"}
	job.Annotations = map[string]string{workload.User: "7"}
	training := &v1.Pod{ObjectMeta: object("training", *metav1.NewControllerRef(job, vc.SchemeGroupVersion.WithKind(jobKind)))}
	build := &batch.Job{ObjectMeta: object("build")}
	build.Labels = map[string]string{"app": "image-create"}
	build.Annotations = map[string]string{packer.AnnotationKeyUserID: "7"}
	image := &v1.Pod{ObjectMeta: object("image", *metav1.NewControllerRef(build, batch.SchemeGroupVersion.WithKind(jobKind)))}
	stale := service.DeepCopy()
	stale.Name = "stale"
	stale.OwnerReferences[0].UID = "stale"
	unknown := &v1.Pod{ObjectMeta: object("other")}
	r := podClient(t, dep, rs, service, job, training, build, image, stale, unknown)
	owner := util.JWTMessage{UserID: 7, AccountID: 4, AccountName: "team"}
	foreign := util.JWTMessage{UserID: 7, AccountID: 5, AccountName: "other"}
	admin := util.JWTMessage{UserID: 10, RolePlatform: model.RoleAdmin}
	for _, tc := range []struct {
		pod                         *v1.Pod
		token                       util.JWTMessage
		read, exec, forward, resize bool
	}{
		{service, owner, true, true, false, false}, {service, admin, true, false, false, false}, {service, foreign, false, false, false, false},
		{training, owner, true, true, true, true}, {training, admin, true, false, true, true}, {training, foreign, false, false, false, false},
		{image, owner, true, false, false, false}, {image, admin, true, false, false, false}, {unknown, admin, false, false, false, false},
		{stale, owner, false, false, false, false},
	} {
		for a, allowed := range []bool{tc.read, tc.exec, tc.forward, tc.resize} {
			_, err := Authorize(t.Context(), r, tc.token, tc.pod.Namespace, tc.pod.Name, Action(a), false)
			if (err == nil) != allowed {
				t.Errorf("%s action %d user %d: %v", tc.pod.Name, a, tc.token.UserID, err)
			}
		}
	}
	if _, err := Authorize(t.Context(), r, admin, "other", service.Name, Read, false); err == nil {
		t.Fatal("foreign namespace accepted")
	}
}

func TestForwardOwners(t *testing.T) {
	job := &vc.Job{ObjectMeta: object("job")}
	controller := metav1.NewControllerRef(job, vc.SchemeGroupVersion.WithKind(jobKind))
	p := &v1.Pod{ObjectMeta: object("pod", *controller)}
	group := &scheduling.PodGroup{ObjectMeta: object("group", *controller)}
	ref := metav1.NewControllerRef(group, scheduling.SchemeGroupVersion.WithKind("PodGroup"))
	ref.Controller = nil
	passive := *controller
	passive.Controller = ptr.To(false)
	for _, owner := range []metav1.OwnerReference{*controller, passive, *ref, *metav1.NewControllerRef(p, v1.SchemeGroupVersion.WithKind("Pod"))} {
		svc := &v1.Service{ObjectMeta: object("forward", owner)}
		k := podClient(t, group, job, p, svc)
		if err := DeleteForwards(t.Context(), k, k, p, svc); err != nil {
			t.Fatal(err)
		}
		svc.OwnerReferences[0].UID = "replaced"
		if ForwardOwner(t.Context(), k, p, svc) {
			t.Fatal("accepted owner with wrong UID")
		}
	}
}

func TestVisibleForwardRequiresController(t *testing.T) {
	d := &apps.Deployment{ObjectMeta: object("web")}
	ref := *metav1.NewControllerRef(d, apps.SchemeGroupVersion.WithKind("Deployment"))
	rs := &apps.ReplicaSet{ObjectMeta: object("rs", ref)}
	p := &v1.Pod{ObjectMeta: object("pod", *metav1.NewControllerRef(rs, apps.SchemeGroupVersion.WithKind("ReplicaSet")))}
	s := &v1.Service{ObjectMeta: object("port", ref)}
	p.Labels = map[string]string{workload.Instance: "123456abcdef"}
	s.Labels = p.Labels
	r := podClient(t, rs, d, p)
	if !VisibleForward(t.Context(), r, p, s) {
		t.Fatal("owned port not visible")
	}
	s.OwnerReferences[0].UID = "foreign"
	if VisibleForward(t.Context(), r, p, s) {
		t.Fatal("shared labels exposed foreign port")
	}
}
