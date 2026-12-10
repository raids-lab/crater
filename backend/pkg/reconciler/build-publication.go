package reconciler

import (
	"context"
	"regexp"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
)

const (
	buildPublicationLogLines = 80
	buildPublicationLogLimit = 128 * 1024
)

var buildKitPushLine = regexp.MustCompile(`^#[0-9]+ pushing manifest for (\S+)@(sha256:[a-f0-9]{64})(?: [0-9.]+s)? done\r?$`)

func (r *BuildKitReconciler) publishedBuildDigest(
	ctx context.Context, job *batchv1.Job, imageLink string, method model.BuildSource,
) string {
	switch method {
	case model.Dockerfile, model.PipApt, model.EnvdAdvanced, model.EnvdRaw:
	default:
		return ""
	}
	var pods corev1.PodList
	if err := r.List(ctx, &pods, client.InNamespace(job.Namespace), client.MatchingLabels{"job-name": job.Name}); err != nil {
		r.log.Error(err, "Unable to read image build Pods", "job", job.Name)
		return ""
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.Status.Phase != corev1.PodSucceeded || !metav1.IsControlledBy(pod, job) {
			continue
		}
		data, err := r.kubeClient.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{
			Container:  "buildkit",
			TailLines:  ptr.To(int64(buildPublicationLogLines)),
			LimitBytes: ptr.To(int64(buildPublicationLogLimit)),
		}).DoRaw(ctx)
		if err != nil {
			r.log.Error(err, "Unable to read the published image digest", "job", job.Name)
			return ""
		}
		return buildKitPublishedDigest(string(data), imageLink)
	}
	return ""
}

// Use the builder's completed push output. The registry tag can already point
// to a different version when this reconciliation runs.
func buildKitPublishedDigest(logs, imageLink string) string {
	var digest string
	for line := range strings.SplitSeq(logs, "\n") {
		match := buildKitPushLine.FindStringSubmatch(line)
		if len(match) == 0 || match[1] != imageLink {
			continue
		}
		if digest != "" && digest != match[2] {
			return ""
		}
		digest = match[2]
	}
	return digest
}
