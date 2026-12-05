package vcjob

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/vcqueue"
)

func TestJobCreationMetadataMatchesQuotaOwner(t *testing.T) {
	for _, token := range []util.JWTMessage{
		{UserID: 7, AccountID: model.DefaultAccountID, AccountName: vcqueue.PublicQueueName},
		{UserID: 7, AccountID: 9, AccountName: "research"},
	} {
		labels, annotations, _ := getLabelAndAnnotations("jupyter", token, "", &CreateJobCommon{}, nil, "crater-cli/1.4.1")
		job := &batch.Job{ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: annotations}, Spec: batch.JobSpec{Queue: vcqueue.ResolveJobQueueName(token)}}
		if !vcjobservice.MatchesUserQueue(job, 7, token.AccountID) || vcjobservice.MatchesUserQueue(job, 8, token.AccountID) || vcjobservice.MatchesUserQueue(job, 7, 5) {
			t.Fatalf("incorrect quota owner for queue %s using submitted metadata", job.Spec.Queue)
		}
	}
}
