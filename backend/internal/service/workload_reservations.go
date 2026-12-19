package service

import (
	"context"
	"slices"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/pkg/utils"
)

const volcanoJobKind = "Job"

// WorkloadReservation records the resources held by an admitted or allocated workload.
type WorkloadReservation struct {
	ID, Kind, Queue            string
	UserID, AccountID          uint
	Resources                  corev1.ResourceList
	Occupied, Running, Inqueue bool
}

func trainingReservation(
	name, queue string,
	user, account uint,
	phase batch.JobPhase,
	group scheduling.PodGroupPhase,
	resources corev1.ResourceList,
) WorkloadReservation {
	admitted := utils.IsJobInqueue(phase, group)
	return WorkloadReservation{
		ID:        name,
		Kind:      volcanoJobKind,
		Queue:     queue,
		UserID:    user,
		AccountID: account,
		Resources: resources,
		Running:   phase == batch.Running,
		Inqueue:   admitted,
		Occupied:  admitted || slices.Contains(QueueQuotaOccupiedJobPhases(), string(phase)),
	}
}
func trainingReservations(jobs []*model.Job) []WorkloadReservation {
	result := make([]WorkloadReservation, 0, len(jobs))
	for _, j := range jobs {
		if j != nil {
			result = append(
				result,
				trainingReservation(j.JobName, j.Queue, j.UserID, j.AccountID, j.Status, j.PodGroupPhase, j.Resources.Data()),
			)
		}
	}
	return result
}

// Include accepted Volcano Jobs before the asynchronous DB observer sees them.
// The uncached API reader makes a successful submission an immediate quota
// reservation; existing DB records are retained to cover deletion/observer lag.
func (s *QueueQuotaService) liveJobReservations(
	ctx context.Context,
	userID, accountID uint,
	records []*model.Job,
	includeWaiting bool,
) ([]WorkloadReservation, error) {
	result := trainingReservations(records)
	if s.servingClient == nil {
		return result, nil
	}
	var list batch.JobList
	if err := s.servingClient.List(ctx, &list, client.InNamespace(s.servingNamespace)); err != nil {
		return nil, err
	}
	groups := &scheduling.PodGroupList{}
	if !includeWaiting {
		if err := s.servingClient.List(ctx, groups, client.InNamespace(s.servingNamespace)); err != nil {
			return nil, err
		}
	}
	phases := livePodGroupPhases(groups)
	known := map[string]bool{}
	for _, r := range result {
		known[r.ID] = true
	}
	for i := range list.Items {
		job := &list.Items[i]
		if known[job.Name] || !vcjobservice.MatchesUserQueue(job, userID, accountID) {
			continue
		}
		phase := phases[job.Name+"/"+string(job.UID)]
		if !includeWaiting && !slices.Contains(QueueQuotaOccupiedJobPhases(), string(job.Status.State.Phase)) &&
			!utils.IsJobInqueue(job.Status.State.Phase, phase) {
			continue
		}
		if utils.IsJobPhaseTerminal(job.Status.State.Phase) {
			continue
		}
		result = append(
			result,
			trainingReservation(
				job.Name,
				job.Spec.Queue,
				userID,
				accountID,
				job.Status.State.Phase,
				phase,
				vcjobservice.CalculateJobResources(job),
			),
		)
	}
	return result, nil
}

func livePodGroupPhases(groups *scheduling.PodGroupList) map[string]scheduling.PodGroupPhase {
	phases := make(map[string]scheduling.PodGroupPhase, len(groups.Items))
	for i := range groups.Items {
		for _, owner := range groups.Items[i].OwnerReferences {
			if owner.Controller != nil && *owner.Controller && owner.UID != "" && owner.Kind == volcanoJobKind &&
				owner.APIVersion == batch.SchemeGroupVersion.String() {
				phases[owner.Name+"/"+string(owner.UID)] = groups.Items[i].Status.Phase
			}
		}
	}
	return phases
}
