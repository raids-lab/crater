// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/constants"
)

func TestConfirmAndStopJobSucceedsWhenJobWasAlreadyDeleted(t *testing.T) {
	db := newGpuAnalysisHandlerTestDB(t, "confirm_stop_deleted_job")
	const jobID uint = 1
	const jobName = "deleted-job"
	if err := db.Exec(
		"INSERT INTO jobs (id, job_name, status, deleted_at) VALUES (?, ?, ?, ?)",
		jobID,
		jobName,
		batch.Completed,
		time.Now(),
	).Error; err != nil {
		t.Fatal(err)
	}

	analysis := model.GpuAnalysis{
		JobID:        jobID,
		JobName:      jobName,
		ReviewStatus: model.ReviewStatusPending,
	}
	if err := db.Create(&analysis).Error; err != nil {
		t.Fatal(err)
	}

	mgr := &GpuAnalysisMgr{
		client: newGpuAnalysisFakeClient(t),
	}
	recorder := requestConfirmAndStopJob(t, mgr, analysis.ID)
	if recorder.Code != http.StatusOK {
		t.Fatalf("POST confirm-stop returned HTTP %d: %s", recorder.Code, recorder.Body.String())
	}

	var updatedAnalysis model.GpuAnalysis
	if err := db.First(&updatedAnalysis, analysis.ID).Error; err != nil {
		t.Fatal(err)
	}
	if updatedAnalysis.ReviewStatus != model.ReviewStatusConfirmed {
		t.Fatalf("review status = %d, want %d", updatedAnalysis.ReviewStatus, model.ReviewStatusConfirmed)
	}

	var deletedJob model.Job
	if err := db.Unscoped().First(&deletedJob, jobID).Error; err != nil {
		t.Fatal(err)
	}
	if !deletedJob.DeletedAt.Valid {
		t.Fatal("confirm-stop restored or modified the soft-deleted job record")
	}
	if deletedJob.Status != batch.Completed {
		t.Fatalf("deleted job status = %s, want %s", deletedJob.Status, batch.Completed)
	}
}

func TestConfirmAndStopJobPreservesCompletedJob(t *testing.T) {
	db, _, analysis, mgr := newGpuNoticeFixture(t, "confirm_stop_completed_job", "completed-owner", "completed-job", true)
	completedAt := time.Date(2026, 12, 27, 10, 30, 0, 0, time.UTC)
	if err := db.Model(&model.Job{}).Where("job_name = ?", analysis.JobName).Updates(map[string]any{
		"status":              batch.Completed,
		"completed_timestamp": completedAt,
	}).Error; err != nil {
		t.Fatal(err)
	}
	before := model.Job{}
	if err := db.Where("job_name = ?", analysis.JobName).First(&before).Error; err != nil {
		t.Fatal(err)
	}

	response := decodeConfirmAndStopResponse(t, requestConfirmAndStopJobBody(t, mgr, analysis.ID, http.NoBody))
	if response.Stopped || !response.AlreadyStopped || response.Warning == "" {
		t.Fatalf("completed-job response = %+v", response)
	}
	var updatedAnalysis model.GpuAnalysis
	if err := db.First(&updatedAnalysis, analysis.ID).Error; err != nil {
		t.Fatal(err)
	}
	if updatedAnalysis.ReviewStatus != model.ReviewStatusConfirmed {
		t.Fatalf("review status = %d, want confirmed", updatedAnalysis.ReviewStatus)
	}
	after := model.Job{}
	if err := db.Where("job_name = ?", analysis.JobName).First(&after).Error; err != nil {
		t.Fatal(err)
	}
	if after.Status != batch.Completed || !after.CompletedTimestamp.Equal(completedAt) {
		t.Fatalf("completed job changed: status=%s completedAt=%v", after.Status, after.CompletedTimestamp)
	}
	var noticeCount int64
	if err := db.Model(&model.Notice{}).Count(&noticeCount).Error; err != nil || noticeCount != 0 {
		t.Fatalf("notice count = %d, err=%v", noticeCount, err)
	}
	job := &batch.Job{}
	if err := mgr.client.Get(context.Background(), client.ObjectKey{
		Name: analysis.JobName, Namespace: config.GetConfig().Namespaces.Job,
	}, job); err != nil {
		t.Fatalf("completed Kubernetes job was deleted: %v", err)
	}
}

func TestConfirmAndStopJobPreservesFreedJob(t *testing.T) {
	db, _, analysis, mgr := newGpuNoticeFixture(t, "confirm_stop_freed_job", "freed-owner", "freed-job", true)
	completedAt := time.Date(2026, 12, 28, 9, 15, 0, 0, time.UTC)
	if err := db.Model(&model.Job{}).Where("job_name = ?", analysis.JobName).Updates(map[string]any{
		"status":              model.Freed,
		"completed_timestamp": completedAt,
	}).Error; err != nil {
		t.Fatal(err)
	}

	body := `{"announcement":{"title":"Freed 不应发布","content":"终态作业不应发布","severity":"normal"}}`
	response := decodeConfirmAndStopResponse(t, requestConfirmAndStopJobBody(t, mgr, analysis.ID, strings.NewReader(body)))
	if response.Stopped || !response.AlreadyStopped || !response.AnnouncementSkipped || response.AnnouncementID != nil || !strings.Contains(response.Warning, "ended") {
		t.Fatalf("freed-job response = %+v", response)
	}
	var updatedAnalysis model.GpuAnalysis
	if err := db.First(&updatedAnalysis, analysis.ID).Error; err != nil {
		t.Fatal(err)
	}
	if updatedAnalysis.ReviewStatus != model.ReviewStatusConfirmed {
		t.Fatalf("review status = %d, want confirmed", updatedAnalysis.ReviewStatus)
	}
	var job model.Job
	if err := db.Where("job_name = ?", analysis.JobName).First(&job).Error; err != nil {
		t.Fatal(err)
	}
	if job.Status != model.Freed || !job.CompletedTimestamp.Equal(completedAt) {
		t.Fatalf("freed job changed: status=%s completedAt=%v", job.Status, job.CompletedTimestamp)
	}
	var noticeCount int64
	if err := db.Model(&model.Notice{}).Count(&noticeCount).Error; err != nil || noticeCount != 0 {
		t.Fatalf("notice count = %d, err=%v", noticeCount, err)
	}
	k8sJob := &batch.Job{}
	if err := mgr.client.Get(context.Background(), client.ObjectKey{
		Name: analysis.JobName, Namespace: config.GetConfig().Namespaces.Job,
	}, k8sJob); err != nil {
		t.Fatalf("freed Kubernetes job was deleted: %v", err)
	}
}

func TestConfirmAndStopJobDoesNotPublishAnnouncementForEndedJob(t *testing.T) {
	db, _, analysis, mgr := newGpuNoticeFixture(t, "confirm_stop_ended_announcement", "ended-owner", "ended-job", false)
	if err := db.Model(&model.Job{}).Where("job_name = ?", analysis.JobName).Updates(map[string]any{
		"status": batch.Completed,
	}).Error; err != nil {
		t.Fatal(err)
	}
	body := `{"announcement":{"title":"不能发布的公告","content":"终态作业不应发布","severity":"normal"}}`
	recorder := requestConfirmAndStopJobBody(t, mgr, analysis.ID, strings.NewReader(body))
	response := decodeConfirmAndStopResponse(t, recorder)
	if response.Stopped || !response.AlreadyStopped || !response.AnnouncementSkipped || response.AnnouncementID != nil || !strings.Contains(response.Warning, "announcement") {
		t.Fatalf("ended-job announcement response = %+v", response)
	}
	var platformCount int64
	if err := db.Model(&model.Notice{}).Where("audience = ?", model.NoticeAudiencePlatform).Count(&platformCount).Error; err != nil || platformCount != 0 {
		t.Fatalf("ended job published %d platform announcements, err=%v", platformCount, err)
	}
	var logCount int64
	if err := db.Model(&model.OperationLog{}).Count(&logCount).Error; err != nil || logCount != 0 {
		t.Fatalf("ended job wrote %d audit logs, err=%v", logCount, err)
	}
}

func TestConfirmAndStopJobPreservesJobWhenKubernetesPhaseTerminal(t *testing.T) {
	db, _, analysis, mgr := newGpuNoticeFixture(t, "confirm_stop_k8s_terminal", "terminal-owner", "terminal-job", false)
	mgr.client = newGpuAnalysisFakeClientWithJobPhase(t, analysis.JobName, batch.Completed)
	response := decodeConfirmAndStopResponse(t, requestConfirmAndStopJobBody(t, mgr, analysis.ID, http.NoBody))
	if response.Stopped || !response.AlreadyStopped {
		t.Fatalf("terminal Kubernetes job response = %+v", response)
	}
	var updatedAnalysis model.GpuAnalysis
	if err := db.First(&updatedAnalysis, analysis.ID).Error; err != nil {
		t.Fatal(err)
	}
	if updatedAnalysis.ReviewStatus != model.ReviewStatusConfirmed {
		t.Fatalf("review status = %d, want confirmed", updatedAnalysis.ReviewStatus)
	}
	var job model.Job
	if err := db.Where("job_name = ?", analysis.JobName).First(&job).Error; err != nil {
		t.Fatal(err)
	}
	if job.Status != batch.Running {
		t.Fatalf("terminal Kubernetes lookup rewrote DB status to %s", job.Status)
	}
	var noticeCount int64
	if err := db.Model(&model.Notice{}).Count(&noticeCount).Error; err != nil || noticeCount != 0 {
		t.Fatalf("notice count = %d, err=%v", noticeCount, err)
	}
}

func TestConfirmAndStopJobCleansUpKubernetesWhenDBAlreadyDeleted(t *testing.T) {
	db, _, analysis, mgr := newGpuNoticeFixture(t, "confirm_stop_db_deleted", "deleted-owner", "deleted-job", false)
	if err := db.Model(&model.Job{}).Where("job_name = ?", analysis.JobName).Update("status", model.Deleted).Error; err != nil {
		t.Fatal(err)
	}
	body := `{"announcement":{"title":"不能发布的公告","content":"用户已自行停止，不应发布","severity":"normal"}}`
	response := decodeConfirmAndStopResponse(t, requestConfirmAndStopJobBody(t, mgr, analysis.ID, strings.NewReader(body)))
	if response.Stopped || !response.AlreadyStopped || !response.AnnouncementSkipped || response.AnnouncementID != nil || !strings.Contains(response.Warning, "announcement") {
		t.Fatalf("already-deleted DB response = %+v", response)
	}
	var noticeCount int64
	if err := db.Model(&model.Notice{}).Count(&noticeCount).Error; err != nil || noticeCount != 0 {
		t.Fatalf("notice count = %d, err=%v", noticeCount, err)
	}
	var logCount int64
	if err := db.Model(&model.OperationLog{}).Count(&logCount).Error; err != nil || logCount != 0 {
		t.Fatalf("audit log count = %d, err=%v", logCount, err)
	}
	job := &batch.Job{}
	if err := mgr.client.Get(context.Background(), client.ObjectKey{
		Name: analysis.JobName, Namespace: config.GetConfig().Namespaces.Job,
	}, job); err == nil {
		t.Fatal("Kubernetes job was not cleaned up for an already-deleted DB record")
	}
}

func TestConfirmAndStopJobRechecksTerminalPhaseAfterClaim(t *testing.T) {
	db, _, analysis, mgr := newGpuNoticeFixture(t, "confirm_stop_recheck_terminal", "recheck-owner", "recheck-job", false)
	mgr.client = &phaseChangingClient{
		Client: mgr.client,
		getJob: func() *batch.Job {
			job := &batch.Job{}
			job.Name = analysis.JobName
			job.Namespace = config.GetConfig().Namespaces.Job
			job.Status.State.Phase = batch.Completed
			return job
		},
	}
	response := decodeConfirmAndStopResponse(t, requestConfirmAndStopJobBody(t, mgr, analysis.ID, http.NoBody))
	if response.Stopped || !response.AlreadyStopped || !strings.Contains(response.Warning, "ended") {
		t.Fatalf("terminal recheck response = %+v", response)
	}
	var job model.Job
	if err := db.Where("job_name = ?", analysis.JobName).First(&job).Error; err != nil {
		t.Fatal(err)
	}
	if job.Status == model.Deleted {
		t.Fatal("terminal recheck overwrote the database job status")
	}
	var noticeCount int64
	if err := db.Model(&model.Notice{}).Count(&noticeCount).Error; err != nil || noticeCount != 0 {
		t.Fatalf("notice count = %d, err=%v", noticeCount, err)
	}
}

func TestConfirmAndStopJobDoesNotMarkReviewWhenKubernetesLookupFails(t *testing.T) {
	db := newGpuAnalysisHandlerTestDB(t, "confirm_stop_kubernetes_error")
	analysis := model.GpuAnalysis{
		JobName:      "unavailable-job",
		ReviewStatus: model.ReviewStatusPending,
	}
	if err := db.Create(&analysis).Error; err != nil {
		t.Fatal(err)
	}

	mgr := &GpuAnalysisMgr{
		client: failingGetClient{
			Client: newGpuAnalysisFakeClient(t),
			err:    io.ErrUnexpectedEOF,
		},
	}
	recorder := requestConfirmAndStopJob(t, mgr, analysis.ID)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("POST confirm-stop returned HTTP %d: %s", recorder.Code, recorder.Body.String())
	}

	var unchangedAnalysis model.GpuAnalysis
	if err := db.First(&unchangedAnalysis, analysis.ID).Error; err != nil {
		t.Fatal(err)
	}
	if unchangedAnalysis.ReviewStatus != model.ReviewStatusPending {
		t.Fatalf("review status = %d, want pending after stop failure", unchangedAnalysis.ReviewStatus)
	}
}

func TestConfirmAndStopJobCreatesOnePersonalNotice(t *testing.T) {
	db, target, analysis, mgr := newGpuNoticeFixture(t, "confirm_stop_personal_notice", "job-owner", "hogging-job", true)
	recorder := requestConfirmAndStopJobBody(t, mgr, analysis.ID, http.NoBody)
	response := decodeConfirmAndStopResponse(t, recorder)
	if !response.Stopped || response.AlreadyStopped || response.NoticeID == nil {
		t.Fatalf("unexpected confirm response: %+v", response)
	}
	assertStopNotice(t, db, target.ID, "hogging-job", "2")

	repeated := decodeConfirmAndStopResponse(t, requestConfirmAndStopJobBody(t, mgr, analysis.ID, http.NoBody))
	if !repeated.AlreadyStopped || repeated.NoticeID != nil {
		t.Fatalf("repeated confirm = %+v", repeated)
	}
	var count int64
	if err := db.Model(&model.Notice{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("notice count = %d, err = %v", count, err)
	}
}

func TestJobResourceSummaryUsesConfiguredGPUTypes(t *testing.T) {
	db := newGpuAnalysisHandlerTestDB(t, "job_resource_summary_gpu_types")
	for name, kind := range map[string]model.CraterResourceType{
		"nvidia.com/gpu":          model.ResourceTypeGPU,
		"nvidia.com/a100":         model.ResourceTypeGPU,
		"nvidia.com/gpucores":     model.ResourceTypeVGPU,
		"nvidia.com/gpumem":       model.ResourceTypeVGPU,
		"vendor.example/gpu-rdma": model.ResourceTypeRDMA,
	} {
		seedConfiguredResource(t, db, name, kind)
	}

	nodes := datatypes.NewJSONType([]string{"node-a", "node-b"})
	tests := []struct {
		name      string
		resources v1.ResourceList
		want      int64
	}{
		{
			name: "vGPU components do not add to GPU cards",
			resources: v1.ResourceList{
				"nvidia.com/gpu":      resource.MustParse("1"),
				"nvidia.com/gpucores": resource.MustParse("50"),
				"nvidia.com/gpumem":   resource.MustParse("50"),
			},
			want: 1,
		},
		{
			name: "custom GPU resource name is counted by type",
			resources: v1.ResourceList{
				"nvidia.com/a100":     resource.MustParse("2"),
				"nvidia.com/gpucores": resource.MustParse("50"),
			},
			want: 2,
		},
		{
			name: "GPU-like names of other types or unconfigured resources are ignored",
			resources: v1.ResourceList{
				"vendor.example/gpu-rdma":  resource.MustParse("7"),
				"unconfigured.example/gpu": resource.MustParse("3"),
			},
			want: 0,
		},
		{
			name: "configured GPU resources are summed",
			resources: v1.ResourceList{
				"nvidia.com/gpu":  resource.MustParse("1"),
				"nvidia.com/a100": resource.MustParse("2"),
			},
			want: 3,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			job := &model.Job{
				Resources: datatypes.NewJSONType(tc.resources),
				Nodes:     nodes,
			}
			got, gotNodes, err := jobResourceSummary(context.Background(), job)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("gpu count = %d, want %d", got, tc.want)
			}
			if gotNodes != "node-a, node-b" {
				t.Fatalf("node names = %q", gotNodes)
			}
		})
	}

	got, gotNodes, err := jobResourceSummary(context.Background(), nil)
	if err != nil || got != 0 || gotNodes != "" {
		t.Fatalf("nil job summary = (%d, %q, %v)", got, gotNodes, err)
	}
}

func TestConfirmAndStopJobNotificationCountsOnlyGPUResources(t *testing.T) {
	db, target, analysis, mgr := newGpuNoticeFixture(
		t, "confirm_stop_configured_gpu_types", "configured-gpu-owner", "configured-gpu-job", true,
	)
	seedConfiguredResource(t, db, "nvidia.com/gpucores", model.ResourceTypeVGPU)
	seedConfiguredResource(t, db, "nvidia.com/gpumem", model.ResourceTypeVGPU)
	var job model.Job
	if err := db.Where("job_name = ?", analysis.JobName).First(&job).Error; err != nil {
		t.Fatal(err)
	}
	job.Resources = datatypes.NewJSONType(v1.ResourceList{
		"nvidia.com/gpu":      resource.MustParse("1"),
		"nvidia.com/gpucores": resource.MustParse("50"),
		"nvidia.com/gpumem":   resource.MustParse("50"),
	})
	if err := db.Model(&job).Update("resources", job.Resources).Error; err != nil {
		t.Fatal(err)
	}

	response := decodeConfirmAndStopResponse(t, requestConfirmAndStopJobBody(t, mgr, analysis.ID, http.NoBody))
	if !response.Stopped || response.NoticeID == nil {
		t.Fatalf("unexpected confirm response: %+v", response)
	}
	assertStopNotice(t, db, target.ID, "configured-gpu-job", "1")
}

func TestConfirmAndStopJobSkipsNoticeWhenResourceTypesUnavailable(t *testing.T) {
	db, _, analysis, mgr := newGpuNoticeFixture(
		t, "confirm_stop_resource_types_unavailable", "type-owner", "type-job", true,
	)
	if err := db.Migrator().DropTable(&model.Resource{}); err != nil {
		t.Fatal(err)
	}

	response := decodeConfirmAndStopResponse(t, requestConfirmAndStopJobBody(t, mgr, analysis.ID, http.NoBody))
	if !response.Stopped || response.NoticeID != nil || !strings.Contains(response.Warning, "resource types") {
		t.Fatalf("resource type failure response = %+v", response)
	}
	var count int64
	if err := db.Model(&model.Notice{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("notice count = %d, err=%v", count, err)
	}
}

func seedConfiguredResource(t *testing.T, db *gorm.DB, name string, kind model.CraterResourceType) {
	t.Helper()
	if err := db.Create(&model.Resource{ResourceName: name, Type: &kind}).Error; err != nil {
		t.Fatal(err)
	}
}

func newGpuNoticeFixture(
	t *testing.T, dbName, userName, jobName string, withResources bool,
) (*gorm.DB, model.User, model.GpuAnalysis, *GpuAnalysisMgr) {
	t.Helper()
	db := newGpuAnalysisHandlerTestDB(t, dbName)
	target := model.User{Name: userName, Nickname: userName, Role: model.RoleUser, Status: model.StatusActive, Space: "/home/" + userName}
	if err := db.Create(&target).Error; err != nil {
		t.Fatal(err)
	}
	job := model.Job{
		Name: jobName, JobName: jobName, UserID: target.ID, AccountID: 1, JobType: model.JobTypeCustom,
		Status: batch.Running,
	}
	if withResources {
		job.Resources = datatypes.NewJSONType(v1.ResourceList{
			"nvidia.com/gpu": resource.MustParse("2"),
		})
		job.Nodes = datatypes.NewJSONType([]string{"node-a"})
		seedConfiguredResource(t, db, "nvidia.com/gpu", model.ResourceTypeGPU)
	}
	if err := db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	analysis := model.GpuAnalysis{JobID: job.ID, JobName: jobName, UserID: target.ID, ReviewStatus: model.ReviewStatusPending}
	if err := db.Create(&analysis).Error; err != nil {
		t.Fatal(err)
	}
	mgr := &GpuAnalysisMgr{
		client:        newGpuAnalysisFakeClientWithJob(t, jobName),
		noticeService: service.NewNoticeService(db),
	}
	return db, target, analysis, mgr
}

func decodeConfirmAndStopResponse(t *testing.T, recorder *httptest.ResponseRecorder) ConfirmAndStopResp {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("confirm-stop returned HTTP %d: %s", recorder.Code, recorder.Body.String())
	}
	var response resputil.Response[ConfirmAndStopResp]
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response.Data
}

func assertStopNotice(t *testing.T, db *gorm.DB, userID uint, jobName, wantGPU string) {
	t.Helper()
	var notice model.Notice
	if err := db.First(&notice).Error; err != nil {
		t.Fatal(err)
	}
	if notice.Audience != model.NoticeAudienceUser || notice.UserID == nil || *notice.UserID != userID ||
		notice.Source != model.NoticeSourceSystem || notice.TemplateKey != "notice.system.gpuStopped" ||
		notice.SourceKey == nil || notice.RelatedType == nil || *notice.RelatedType != model.NoticeRelatedTypeJob {
		t.Fatalf("unexpected personal notice: %+v", notice)
	}
	var params map[string]string
	if err := json.Unmarshal(notice.TemplateParams, &params); err != nil {
		t.Fatal(err)
	}
	if params["jobName"] != jobName || params["gpu"] != wantGPU || params["nodes"] != "node-a" {
		t.Fatalf("unexpected template params: %+v", params)
	}
	if !strings.Contains(notice.Content, "涉及 GPU："+wantGPU+" 张") {
		t.Fatalf("unexpected notice content: %q", notice.Content)
	}
}

func assertAnnouncementPublished(t *testing.T, response ConfirmAndStopResp) {
	t.Helper()
	if response.AnnouncementSkipped || response.AnnouncementID == nil {
		t.Fatalf("announcement was not published: %+v", response)
	}
}

func TestConfirmAndStopJobCreatesNoticeWhenMarkConfirmedFails(t *testing.T) {
	db, target, analysis, mgr := newGpuNoticeFixture(t, "confirm_stop_mark_failure", "mark-failure-owner", "mark-failure-job", true)
	trigger := fmt.Sprintf(`CREATE TRIGGER fail_confirm BEFORE UPDATE ON gpu_analyses
		WHEN NEW.review_status = %d
		BEGIN SELECT RAISE(ABORT, 'forced confirmation failure'); END`, model.ReviewStatusConfirmed)
	if err := db.Exec(trigger).Error; err != nil {
		t.Fatal(err)
	}

	first := requestConfirmAndStopJobBody(t, mgr, analysis.ID, http.NoBody)
	if first.Code != http.StatusInternalServerError {
		t.Fatalf("first confirm-stop returned HTTP %d: %s", first.Code, first.Body.String())
	}
	assertStopNotice(t, db, target.ID, "mark-failure-job", "2")
	var pending model.GpuAnalysis
	if err := db.First(&pending, analysis.ID).Error; err != nil {
		t.Fatal(err)
	}
	if pending.ReviewStatus != model.ReviewStatusPending {
		t.Fatalf("review status = %d, want pending after confirmation failure", pending.ReviewStatus)
	}

	if err := db.Exec("DROP TRIGGER fail_confirm").Error; err != nil {
		t.Fatal(err)
	}
	repeated := decodeConfirmAndStopResponse(t, requestConfirmAndStopJobBody(t, mgr, analysis.ID, http.NoBody))
	if !repeated.AlreadyStopped || repeated.NoticeID != nil {
		t.Fatalf("retry after confirmation failure = %+v", repeated)
	}
	var confirmed model.GpuAnalysis
	if err := db.First(&confirmed, analysis.ID).Error; err != nil {
		t.Fatal(err)
	}
	if confirmed.ReviewStatus != model.ReviewStatusConfirmed {
		t.Fatalf("review status = %d, want confirmed after retry", confirmed.ReviewStatus)
	}
	var count int64
	if err := db.Model(&model.Notice{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("notice count = %d, err = %v", count, err)
	}
}

func TestConfirmAndStopJobAllowsAnnouncementOnRetryAfterMarkFailure(t *testing.T) {
	db, target, analysis, mgr := newGpuNoticeFixture(t, "confirm_stop_retry_announcement", "retry-announcement-owner", "retry-announcement-job", true)
	trigger := fmt.Sprintf(`CREATE TRIGGER fail_retry_confirm BEFORE UPDATE ON gpu_analyses
		WHEN NEW.review_status = %d
		BEGIN SELECT RAISE(ABORT, 'forced confirmation failure'); END`, model.ReviewStatusConfirmed)
	if err := db.Exec(trigger).Error; err != nil {
		t.Fatal(err)
	}
	first := requestConfirmAndStopJobBody(t, mgr, analysis.ID, http.NoBody)
	if first.Code != http.StatusInternalServerError {
		t.Fatalf("first confirm-stop returned HTTP %d: %s", first.Code, first.Body.String())
	}
	assertStopNotice(t, db, target.ID, "retry-announcement-job", "2")
	if err := db.Exec("DROP TRIGGER fail_retry_confirm").Error; err != nil {
		t.Fatal(err)
	}

	body := `{"announcement":{"title":"重试公告","content":"管理员已停止作业。","severity":"important"}}`
	response := decodeConfirmAndStopResponse(t, requestConfirmAndStopJobBody(t, mgr, analysis.ID, strings.NewReader(body)))
	if !response.AlreadyStopped || response.AnnouncementSkipped || response.AnnouncementID == nil {
		t.Fatalf("retry response = %+v", response)
	}
	var platformCount int64
	if err := db.Model(&model.Notice{}).Where("audience = ?", model.NoticeAudiencePlatform).Count(&platformCount).Error; err != nil || platformCount != 1 {
		t.Fatalf("platform announcement count = %d, err=%v", platformCount, err)
	}
	var userCount int64
	if err := db.Model(&model.Notice{}).Where("audience = ?", model.NoticeAudienceUser).Count(&userCount).Error; err != nil || userCount != 1 {
		t.Fatalf("personal notice count = %d, err=%v", userCount, err)
	}
}

func TestConfirmAndStopJobOptionalPlatformAnnouncement(t *testing.T) {
	db, _, analysis, mgr := newGpuNoticeFixture(t, "confirm_stop_announcement", "announcement-owner", "announcement-job", false)
	body := `{"announcement":{"title":"资源使用提醒","content":"请合理使用 GPU 资源。","severity":"important"}}`
	recorder := requestConfirmAndStopJobBody(t, mgr, analysis.ID, strings.NewReader(body))
	if recorder.Code != http.StatusOK {
		t.Fatalf("confirm-stop returned HTTP %d: %s", recorder.Code, recorder.Body.String())
	}
	firstResponse := decodeConfirmAndStopResponse(t, recorder)
	assertAnnouncementPublished(t, firstResponse)
	var platform model.Notice
	if err := db.Where("audience = ?", model.NoticeAudiencePlatform).First(&platform).Error; err != nil {
		t.Fatal(err)
	}
	if platform.Source != model.NoticeSourceAdmin || platform.CreatedBy != "gpu-admin" {
		t.Fatalf("unexpected platform announcement: %+v", platform)
	}
	var logs []model.OperationLog
	if err := db.Find(&logs).Error; err != nil || len(logs) != 1 || logs[0].OperationType != constants.OpTypePublishNotice {
		t.Fatalf("announcement audit logs = %+v, err=%v", logs, err)
	}

	// Replaying the same confirm-stop request must not publish a second
	// announcement or write a second audit entry.
	repeat := decodeConfirmAndStopResponse(t, requestConfirmAndStopJobBody(t, mgr, analysis.ID, strings.NewReader(body)))
	if !repeat.AlreadyStopped || repeat.NoticeID != nil {
		t.Fatalf("repeated announcement request = %+v", repeat)
	}
	assertAnnouncementPublished(t, repeat)
	var platformCount int64
	if err := db.Model(&model.Notice{}).Where("audience = ?", model.NoticeAudiencePlatform).Count(&platformCount).Error; err != nil || platformCount != 1 {
		t.Fatalf("platform announcement count = %d, err=%v", platformCount, err)
	}
	if err := db.Find(&logs).Error; err != nil || len(logs) != 1 {
		t.Fatalf("audit logs after replay = %+v, err=%v", logs, err)
	}
}

func TestConfirmAndStopJobNotificationFailureStillStops(t *testing.T) {
	db := newGpuAnalysisHandlerTestDB(t, "confirm_stop_notice_failure")
	target := model.User{Name: "failure-owner", Nickname: "Owner", Role: model.RoleUser, Status: model.StatusActive, Space: "/home/failure-owner"}
	if err := db.Create(&target).Error; err != nil {
		t.Fatal(err)
	}
	jobName := "failure-job"
	job := model.Job{
		Name: jobName, JobName: jobName, UserID: target.ID, AccountID: 1, JobType: model.JobTypeCustom,
		Status: batch.Running,
	}
	if err := db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	analysis := model.GpuAnalysis{JobID: job.ID, JobName: jobName, UserID: target.ID, ReviewStatus: model.ReviewStatusPending}
	if err := db.Create(&analysis).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().DropTable(&model.Notice{}); err != nil {
		t.Fatal(err)
	}
	mgr := &GpuAnalysisMgr{
		client:        newGpuAnalysisFakeClientWithJob(t, jobName),
		noticeService: service.NewNoticeService(db),
	}
	recorder := requestConfirmAndStopJobBody(t, mgr, analysis.ID, http.NoBody)
	if recorder.Code != http.StatusOK {
		t.Fatalf("confirm-stop returned HTTP %d: %s", recorder.Code, recorder.Body.String())
	}
	var response resputil.Response[ConfirmAndStopResp]
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if !response.Data.Stopped || response.Data.Warning == "" {
		t.Fatalf("notification failure response = %+v", response.Data)
	}
}

func newGpuAnalysisHandlerTestDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+name+"?mode=memory&cache=shared"), &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.GpuAnalysis{}, &model.Notice{}, &model.NoticeRead{}, &model.OperationLog{}, &model.Resource{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE jobs (
		id INTEGER PRIMARY KEY,
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME,
		name TEXT,
		job_name TEXT NOT NULL,
		user_id INTEGER,
		account_id INTEGER,
		job_type TEXT,
		client_info TEXT,
		waiting_tolerance_seconds INTEGER,
		status TEXT,
		queue TEXT,
		pod_group_phase TEXT,
		creation_timestamp DATETIME,
		running_timestamp DATETIME,
		completed_timestamp DATETIME,
		nodes TEXT,
		resources TEXT,
		attributes TEXT,
		template TEXT,
		alert_enabled NUMERIC,
		reminded NUMERIC,
		keep_when_low_resource_usage NUMERIC,
		locked_timestamp DATETIME,
		last_settled_at DATETIME,
		billed_points_total INTEGER,
		profile_data TEXT,
		schedule_data TEXT,
		events TEXT,
		terminated_states TEXT
	)`).Error; err != nil {
		t.Fatal(err)
	}
	query.SetDefault(db)
	return db
}

func newGpuAnalysisFakeClient(t *testing.T) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := batch.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).Build()
}

func newGpuAnalysisFakeClientWithJob(t *testing.T, jobName string) client.Client {
	return newGpuAnalysisFakeClientWithJobPhase(t, jobName, "")
}

func newGpuAnalysisFakeClientWithJobPhase(t *testing.T, jobName string, phase batch.JobPhase) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := batch.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	job := &batch.Job{}
	job.Name = jobName
	job.Namespace = config.GetConfig().Namespaces.Job
	job.Status.State.Phase = phase
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(job).Build()
}

func requestConfirmAndStopJobBody(
	t *testing.T, mgr *GpuAnalysisMgr, analysisID uint, body io.Reader,
) *httptest.ResponseRecorder {
	t.Helper()
	router := gin.New()
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{Username: "gpu-admin", RolePlatform: model.RoleAdmin})
		c.Next()
	})
	mgr.RegisterAdmin(router.Group("/v1/admin/gpu-analysis"))
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/admin/gpu-analysis/"+fmt.Sprint(analysisID)+"/confirm-stop",
		body,
	)
	if body != http.NoBody {
		request.Header.Set("Content-Type", "application/json")
	}
	router.ServeHTTP(recorder, request)
	return recorder
}

func requestConfirmAndStopJob(t *testing.T, mgr *GpuAnalysisMgr, analysisID uint) *httptest.ResponseRecorder {
	t.Helper()
	router := gin.New()
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{Username: "gpu-admin", RolePlatform: model.RoleAdmin})
		c.Next()
	})
	mgr.RegisterAdmin(router.Group("/v1/admin/gpu-analysis"))

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/admin/gpu-analysis/"+fmt.Sprint(analysisID)+"/confirm-stop",
		http.NoBody,
	)
	router.ServeHTTP(recorder, request)
	return recorder
}

type failingGetClient struct {
	client.Client
	err error
}

func (c failingGetClient) Get(context.Context, client.ObjectKey, client.Object, ...client.GetOption) error {
	return c.err
}

type phaseChangingClient struct {
	client.Client
	gets   int
	getJob func() *batch.Job
}

func (c *phaseChangingClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	c.gets++
	if c.gets == 2 {
		job, ok := obj.(*batch.Job)
		if !ok {
			return c.Client.Get(ctx, key, obj, opts...)
		}
		job.Name = key.Name
		job.Namespace = key.Namespace
		job.Status.State.Phase = c.getJob().Status.State.Phase
		return nil
	}
	return c.Client.Get(ctx, key, obj, opts...)
}
