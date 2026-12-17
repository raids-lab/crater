package deployment

import (
	"testing"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

func shmTemplate(size string) *Template {
	in := validTemplate()
	in.Resources["memory"] = "8Gi"
	in.ShmSize = size
	return in
}

func checkSHM(t *testing.T, d *apps.Deployment, size string) {
	t.Helper()
	spec := &d.Spec.Template.Spec
	mounts := spec.Containers[0].VolumeMounts
	if got := describe(&d.Spec.Template); got == nil || got.ShmSize != size {
		t.Fatal("logical shmSize", got)
	}
	if size == "" {
		if len(spec.Volumes)+len(mounts) != 0 {
			t.Fatal("stale shared memory mount")
		}
		return
	}
	if len(spec.Volumes) != 1 || spec.Volumes[0].Name != shmVolume || len(mounts) != 1 ||
		mounts[0].Name != shmVolume || mounts[0].MountPath != shmPath {
		t.Fatal("shared memory mount missing or duplicated")
	}
	empty := spec.Volumes[0].EmptyDir
	if empty == nil || empty.Medium != v1.StorageMediumMemory || empty.SizeLimit == nil || empty.SizeLimit.String() != size {
		t.Fatal("invalid emptyDir", empty)
	}
}

func TestSharedMemoryValidation(t *testing.T) {
	for _, size := range []string{"0", "-1Gi", "9Gi", "invalid"} {
		if _, err := BuildTemplate(shmTemplate(size), nil); err == nil {
			t.Fatal("invalid size", size)
		}
	}
	for _, path := range []string{"/dev", "/dev/shm", "/dev/shm/cache", "/x/../dev/shm"} {
		in := shmTemplate("1Gi")
		in.VolumeMounts = []util.VolumeMount{{Type: util.FileType, SubPath: "public", MountPath: path}}
		if _, err := BuildTemplate(in, nil); err == nil {
			t.Fatal("reserved mount accepted", path)
		}
	}
	tpl, err := BuildTemplate(shmTemplate("8Gi"), nil)
	if err != nil {
		t.Fatal(err)
	}
	delete(tpl.Spec.Containers[0].Resources.Limits, v1.ResourceMemory)
	if err := authorizeMounts(t.Context(), tenant, &tpl); err == nil {
		t.Fatal("accepted historical revision with no memory limit")
	}
}

func TestSharedMemoryVolumeName(t *testing.T) {
	pvc := &config.GetConfig().Storage.PVC
	old := *pvc
	t.Cleanup(func() { *pvc = old })
	in := shmTemplate("1Gi")
	in.VolumeMounts = []util.VolumeMount{{Type: util.FileType, SubPath: "public/data", MountPath: "/data"}}
	tpl, err := BuildTemplate(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	pvc.ReadWriteMany, pvc.ReadOnlyMany = shmVolume, nil
	if _, err := BuildTemplate(in, nil); err == nil {
		t.Fatal("accepted reserved PVC name during build")
	}
	if err := authorizeMounts(t.Context(), tenant, &tpl); err == nil {
		t.Fatal("accepted PVC using the shared memory volume name")
	}
}

func TestSharedMemoryLifecycle(t *testing.T) {
	ctx := t.Context()
	m := newManager(t)
	run := func(c *Change, size string) *apps.Deployment {
		t.Helper()
		c.Name = testName
		d, err := m.Apply(ctx, tenant, c)
		if err != nil {
			t.Fatal(c.Op, err)
		}
		checkSHM(t, d, size)
		return d
	}
	d := run(&Change{Op: Create, Input: Input{Replicas: ptr.To(int32(0)), Template: shmTemplate("4096Mi")}}, "4Gi")
	before := d.Spec.Template.DeepCopy()
	d = run(&Change{Op: Update, Input: Input{Template: shmTemplate("4Gi")}}, "4Gi")
	if !equality.Semantic.DeepEqual(before, &d.Spec.Template) {
		t.Fatal("equivalent quantities caused template drift")
	}
	d = run(&Change{Op: Update, Input: Input{ResourceVersion: d.ResourceVersion, Network: &Network{Ports: []Port{}}}}, "4Gi")
	if !equality.Semantic.DeepEqual(before, &d.Spec.Template) {
		t.Fatal("network update touched shared memory")
	}
	for _, size := range []string{"2Gi", "", "1Gi"} {
		run(&Change{Op: Update, Input: Input{Template: shmTemplate(size)}}, size)
	}
	run(&Change{Op: Restart}, "1Gi")
	for _, n := range []int32{3, 1, 0} {
		run(&Change{Op: Scale, Input: Input{Replicas: &n}}, "1Gi")
	}
}

func TestSharedMemoryRollback(t *testing.T) {
	d := fixture(t, 1)
	revision := func(id, size string) *apps.ReplicaSet {
		rs := &apps.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "rs-" + id, Namespace: testNS,
			Annotations: map[string]string{revisionKey: id}, OwnerReferences: []metav1.OwnerReference{
				*metav1.NewControllerRef(d, apps.SchemeGroupVersion.WithKind("Deployment"))}}}
		var err error
		rs.Spec.Template, err = BuildTemplate(shmTemplate(size), d.Labels)
		if err != nil {
			t.Fatal(err)
		}
		rs.Spec.Replicas = ptr.To(int32(0))
		return rs
	}
	bad := revision("3", "4Gi")
	bad.Spec.Template.Spec.Containers[0].Resources.Limits = d.Spec.Template.Spec.Containers[0].Resources.Limits.DeepCopy()
	m := newManager(t, d, revision("1", ""), revision("2", "4Gi"), bad)
	for _, rev := range []int64{2, 1, 3} {
		got, err := m.Apply(t.Context(), tenant, &Change{Op: Rollback, Input: Input{Name: d.Name}, Revision: rev})
		if rev == 3 {
			if err == nil {
				t.Fatal("rollback accepted oversized shared memory")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		checkSHM(t, got, map[int64]string{1: "", 2: "4Gi"}[rev])
	}
}
