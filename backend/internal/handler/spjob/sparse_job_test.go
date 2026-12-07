package spjob

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/handler/vcjob"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
	recommenddljobapi "github.com/raids-lab/crater/pkg/apis/recommenddljob/v1"
	"github.com/raids-lab/crater/pkg/crclient"
)

func newSparseTestManager(t *testing.T, job *recommenddljobapi.RecommendDLJob) *SparseJobMgr {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := recommenddljobapi.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.User{Name: "alice", Nickname: "Alice"}).Error; err != nil {
		t.Fatal(err)
	}
	oldUser := query.User
	query.SetDefault(db)
	t.Cleanup(func() { query.User = oldUser })

	return &SparseJobMgr{
		jobclient: &crclient.RecommendDLJobController{
			Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(job).Build(),
		},
	}
}

func newSparseJobForTest() *recommenddljobapi.RecommendDLJob {
	job := &recommenddljobapi.RecommendDLJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sparse-no-pod",
			Namespace: dlNamespace,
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
	return job
}

func sparseTestContext(t *testing.T, username string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	util.SetJWTContext(c, util.JWTMessage{
		Username:     username,
		AccountName:  "default",
		RolePlatform: model.RoleUser,
	})
	return c, recorder
}

func TestSparseListWithoutPod(t *testing.T) {
	job := newSparseJobForTest()
	mgr := newSparseTestManager(t, job)
	c, recorder := sparseTestContext(t, "alice")

	mgr.List(c)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Code int             `json:"code"`
		Data []vcjob.JobResp `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Data) != 1 {
		t.Fatalf("jobs = %d, want 1", len(response.Data))
	}
	got := response.Data[0]
	if got.Status != string(batch.Running) {
		t.Fatalf("status = %q, want %q", got.Status, batch.Running)
	}
	if got.ClientInfo == nil || got.ClientInfo.Type != model.ClientTypeWeb {
		t.Fatalf("clientInfo = %+v, want web", got.ClientInfo)
	}
	if got.Resources.Cpu().String() != "100m" {
		t.Fatalf("resources = %v, want 100m CPU", got.Resources)
	}
}

func TestSparseDetailWithoutPodAndPermission(t *testing.T) {
	job := newSparseJobForTest()
	mgr := newSparseTestManager(t, job)
	c, recorder := sparseTestContext(t, "alice")
	c.Params = gin.Params{{Key: "name", Value: job.Name}}

	mgr.GetByName(c)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Code int                 `json:"code"`
		Data vcjob.JobDetailResp `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Data.ClientInfo == nil || response.Data.ClientInfo.Type != model.ClientTypeWeb {
		t.Fatalf("clientInfo = %+v, want web", response.Data.ClientInfo)
	}

	other, otherRecorder := sparseTestContext(t, "bob")
	other.Params = gin.Params{{Key: "name", Value: job.Name}}
	mgr.GetByName(other)
	if otherRecorder.Code != http.StatusForbidden {
		t.Fatalf("other user status = %d, want 403; body = %s", otherRecorder.Code, otherRecorder.Body.String())
	}
}
