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

package vcjob

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/util/retry"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/utils"
)

const (
	agentJobAttemptKey     = "crater-agent-job-attempt"
	agentJobReceiptTimeout = 3 * time.Second
)

type agentJobAttempt struct {
	claim             *service.AgentJobSubmissionClaim
	conversations     *service.AgentConversationService
	succeeded         bool
	uncertain         bool
	checkedActivation bool
	failureCode       string
}

// withAgentJobSubmission consumes the confirmation before any of the regular
// handler's checks, so every rejection can produce an authoritative receipt.
func withAgentJobSubmission(prefix string, create gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.GetHeader(service.AgentJobSubmissionHeader)
		if header == "" {
			create(c)
			return
		}
		body, err := c.GetRawData()
		if err != nil {
			resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("cannot read confirmed job request"))
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
		digest := sha256.Sum256(body)
		token := util.GetToken(c)
		ctx := c.Request.Context()
		conversations := service.NewAgentConversationService(query.GetDB())
		claim, err := conversations.TakeJobSubmission(ctx, token.UserID, token.AccountID, prefix, header, hex.EncodeToString(digest[:]))
		if err != nil {
			resputil.HandleError(c, err)
			return
		}
		attempt := &agentJobAttempt{claim: claim, conversations: conversations, uncertain: true}
		defer attempt.recordFailure(c)
		if _, err := getJob(ctx, claim.SourceJob, &token); err != nil {
			attempt.uncertain = false
			if errors.Is(err, gorm.ErrRecordNotFound) {
				err = bizerr.Forbidden.PermissionDenied.New("source job is no longer accessible")
			}
			handleJobSubmissionError(c, err)
			return
		}
		c.Set(agentJobAttemptKey, attempt)
		create(c)
		if !attempt.checkedActivation && c.Writer.Status() >= http.StatusBadRequest {
			attempt.uncertain = false
		}
	}
}

func jobSubmissionName(c *gin.Context, token util.JWTMessage, prefix string) string {
	if attempt, _ := c.Value(agentJobAttemptKey).(*agentJobAttempt); attempt != nil {
		return attempt.claim.JobName
	}
	return utils.GenerateJobName(prefix, token.Username)
}

func (attempt *agentJobAttempt) completeActivation(ctx context.Context, cli client.Client, job *batch.Job, err error) {
	attempt.checkedActivation = true
	var uncertain *vcjobservice.UncertainActivationError
	attempt.uncertain = errors.As(err, &uncertain)
	if err != nil {
		return
	}

	attempt.succeeded = true
	// Recovery can verify a completed activation even if the conversation
	// database temporarily cannot store the receipt.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agentJobReceiptTimeout)
	defer cancel()
	if err := markAgentJobActivation(persistCtx, cli, job, attempt.claim.Revision); err != nil {
		klog.Warningf("mark completed Agent activation %q: %v", job.Name, err)
	}
	receiptCtx, cancelReceipt := context.WithTimeout(context.WithoutCancel(ctx), agentJobReceiptTimeout)
	defer cancelReceipt()
	if err := attempt.conversations.FinishJobSubmission(receiptCtx, attempt.claim); err != nil {
		klog.Warningf("record completed Agent activation %q: %v", job.Name, err)
	}
}

func markAgentJobActivation(ctx context.Context, cli client.Client, job *batch.Job, revision string) error {
	current := job.DeepCopy()
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if current.UID != job.UID {
			return bizerr.Conflict.ResourceStatusError.New("job UID changed during activation")
		}
		before := current.DeepCopy()
		if current.Annotations == nil {
			current.Annotations = make(map[string]string)
		}
		current.Annotations[vcjobservice.AnnotationKeyAgentJobCompleted] = revision
		patch := client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})
		err := cli.Patch(ctx, current, patch)
		if apierrors.IsConflict(err) {
			current = &batch.Job{}
			if readErr := cli.Get(ctx, client.ObjectKeyFromObject(job), current); readErr != nil {
				return readErr
			}
		}
		return err
	})
}

func (attempt *agentJobAttempt) recordFailure(c *gin.Context) {
	if attempt.succeeded {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), agentJobReceiptTimeout)
	defer cancel()
	code := attempt.failureCode
	if code == "" {
		code = agentJobFailureCode(c)
	}
	if err := attempt.conversations.RecordJobSubmissionFailure(ctx, attempt.claim, attempt.uncertain, code); err != nil {
		klog.Warningf("record unsuccessful Agent job submission %q: %v", attempt.claim.JobName, err)
	}
}

func recordAgentJobError(ctx context.Context, code string) {
	if attempt, _ := ctx.Value(agentJobAttemptKey).(*agentJobAttempt); attempt != nil {
		attempt.failureCode = code
	}
}

func agentJobFailureCode(c *gin.Context) string {
	code := resputil.ResponseCode(c)
	if code == bizerr.Conflict.JobAdmissionFailed {
		return "admission_failed"
	}
	switch code.Group() {
	case http.StatusUnauthorized, http.StatusForbidden:
		return "permission_denied"
	case http.StatusBadRequest:
		return "invalid_request"
	default:
		return "request_failed"
	}
}
