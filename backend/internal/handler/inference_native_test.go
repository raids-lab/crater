package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/raids-lab/crater/internal/kthena/kthenatest"
	"github.com/raids-lab/crater/internal/service/inference"

	"github.com/gin-gonic/gin"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/util"
)

func TestKthenaNativeDeletionUsesRootIdentity(t *testing.T) {
	req := kthenatest.Request(t)
	serving := kthenatest.Root(t, req)
	c := kthenatest.Client(serving)
	mgr := testInferenceHandler(&inference.Options{Client: c, Namespace: "jobs"})
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/", http.NoBody)
	ctx.Params = gin.Params{{Key: "id", Value: serving.GetLabels()[kthena.PodDeploymentLabel]}}
	util.SetJWTContext(ctx, util.JWTMessage{UserID: 1, AccountID: 2})
	mgr.deploymentHandler(false, mgr.deleteKthenaService)(ctx)
	if recorder.Code != http.StatusOK {
		t.Fatalf("delete returned %d: %s", recorder.Code, recorder.Body.String())
	}
	if _, err := kthena.GetDeployment(t.Context(), c, client.ObjectKeyFromObject(serving)); !apierrors.IsNotFound(err) {
		t.Fatalf("root still exists: %v", err)
	}
}
