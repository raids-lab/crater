package spjob

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
	recommenddljobapi "github.com/raids-lab/crater/pkg/apis/recommenddljob/v1"
)

func TestClientInfoFromAnnotations(t *testing.T) {
	tests := []struct {
		name string
		info *util.ClientInfo
		raw  map[string]string
	}{
		{
			name: "web",
			info: &util.ClientInfo{Type: model.ClientTypeWeb, OS: "Android", Browser: "Chrome"},
		},
		{
			name: "cli",
			info: &util.ClientInfo{Type: model.ClientTypeCLI, Version: "1.4.1"},
		},
		{name: "empty"},
		{name: "invalid", raw: map[string]string{"crater.raids.io/client-info": "{"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			annotations := map[string]string{}
			if tt.info != nil {
				vcjobservice.ApplyClientInfoAnnotations(annotations, *tt.info)
			}
			if tt.raw != nil {
				annotations = tt.raw
			}
			got := clientInfoFromAnnotations(annotations)
			if tt.info == nil {
				if got != nil {
					t.Fatalf("clientInfoFromAnnotations = %+v, want nil", got)
				}
				return
			}
			if got == nil || *got != *tt.info {
				t.Fatalf("clientInfoFromAnnotations = %+v, want %+v", got, tt.info)
			}
		})
	}
}

func TestBuildSparseJobRespWithoutPod(t *testing.T) {
	job := &recommenddljobapi.RecommendDLJob{
		ObjectMeta: metav1.ObjectMeta{
			Name: "sparse-no-pod",
			Annotations: map[string]string{
				AnnotationKeyTaskName: "sparse-demo",
			},
		},
		Spec: recommenddljobapi.RecommendDLJobSpec{
			Username: "alice",
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Resources: corev1.ResourceRequirements{
							Limits: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("100m"),
							},
						},
					}},
				},
			},
		},
		Status: recommenddljobapi.RecommendDLJobStatus{
			Phase: recommenddljobapi.TrainingJobRunning,
		},
	}
	vcjobservice.ApplyClientInfoAnnotations(job.Annotations, util.ClientInfo{
		Type: model.ClientTypeWeb, OS: "Linux", Browser: "Chrome",
	})

	got := buildSparseJobResp(job, nil, &model.User{Name: "alice", Nickname: "Alice"}, "default")
	if got.Name != "sparse-demo" || got.JobName != "sparse-no-pod" {
		t.Fatalf("unexpected job identity: %+v", got)
	}
	if got.Status != string(batch.Running) {
		t.Fatalf("status = %q, want %q", got.Status, batch.Running)
	}
	if got.ClientInfo == nil || got.ClientInfo.Type != model.ClientTypeWeb {
		t.Fatalf("clientInfo = %+v, want web", got.ClientInfo)
	}
	if len(got.Nodes) != 0 {
		t.Fatalf("nodes = %v, want empty", got.Nodes)
	}
	if got.Resources.Cpu().String() != "100m" {
		t.Fatalf("resources = %v, want 100m CPU", got.Resources)
	}
}

func TestSparseJobPhase(t *testing.T) {
	tests := []struct {
		in   recommenddljobapi.TrainingJobStatus
		want batch.JobPhase
	}{
		{recommenddljobapi.TrainingJobInitial, batch.Pending},
		{recommenddljobapi.TrainingJobPending, batch.Pending},
		{recommenddljobapi.TrainingJobRunning, batch.Running},
		{recommenddljobapi.TrainingJobFinished, batch.Completed},
		{recommenddljobapi.TrainingJobFailed, batch.Failed},
	}
	for _, tt := range tests {
		if got := sparseJobPhase(tt.in); got != tt.want {
			t.Errorf("sparseJobPhase(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestSparseRolePermit(t *testing.T) {
	mgr := &SparseJobMgr{}
	user := &util.JWTMessage{Username: "alice", RolePlatform: model.RoleUser}
	if !mgr.rolePermit(user, "alice") {
		t.Fatal("owner should be allowed")
	}
	if mgr.rolePermit(user, "bob") {
		t.Fatal("other user must not be allowed")
	}
	admin := &util.JWTMessage{Username: "admin", RolePlatform: model.RoleAdmin}
	if !mgr.rolePermit(admin, "bob") {
		t.Fatal("admin should be allowed")
	}
}
