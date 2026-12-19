package tool

import (
	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/resputil"
)

func allowJobTool(c *gin.Context, pod *corev1.Pod) bool {
	if !kthena.IsServingPod(pod) {
		return true
	}
	resputil.HandleError(c, bizerr.Forbidden.PermissionDenied.New("use the deployment page to inspect inference Pods"))
	return false
}

func getJobToolPod(c *gin.Context, kube kubernetes.Interface, namespace, name string) (*corev1.Pod, bool) {
	pod, err := kube.CoreV1().Pods(namespace).Get(c.Request.Context(), name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		resputil.HandleError(c, bizerr.NotFound.K8sResourceNotFound.New("Pod does not exist"))
	case err != nil:
		resputil.HandleError(c, bizerr.Internal.K8sServiceError.Wrap(err, "read Pod failed"))
	default:
		return pod, allowJobTool(c, pod)
	}
	return nil, false
}

func (mgr *APIServerMgr) requireJobToolPod(c *gin.Context) {
	if _, ok := getJobToolPod(c, mgr.kubeClient, c.Param("namespace"), c.Param("name")); !ok {
		c.Abort()
	}
}
