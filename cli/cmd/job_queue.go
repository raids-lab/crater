package cmd

import (
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/raids-lab/crater/cli/internal/api"
	"github.com/raids-lab/crater/cli/internal/i18n"
	"github.com/raids-lab/crater/cli/internal/output"
	"github.com/spf13/cobra"
)

var jobQueueCmd = &cobra.Command{
	Use:   "queue",
	Short: "Show queued jobs in the active account",
	Args:  noArgs,
	RunE:  runJobQueue,
}

var adminJobQueueCmd = &cobra.Command{
	Use:   "queue",
	Short: "Show queued jobs across accounts",
	Args:  noArgs,
	RunE:  runAdminJobQueue,
}

func runJobQueue(cmd *cobra.Command, _ []string) error {
	client, err := activeAPIClient()
	if err != nil {
		return err
	}
	mine, _ := cmd.Flags().GetBool("mine")
	snapshot, err := client.GetJobQueue(mine)
	if err != nil {
		return cliErrFromAPI(err)
	}
	return writeJobQueue(snapshot)
}

func runAdminJobQueue(cmd *cobra.Command, _ []string) error {
	client, err := activeAPIClient()
	if err != nil {
		return err
	}
	snapshot, err := client.GetAdminJobQueue()
	if err != nil {
		return cliErrFromAPI(err)
	}
	if cmd.Flags().Changed("account") {
		id, _ := cmd.Flags().GetUint("account")
		snapshot.Jobs = slices.DeleteFunc(snapshot.Jobs, func(job api.QueuedJob) bool {
			return job.AccountID != id
		})
	}
	return writeJobQueue(snapshot)
}

func writeJobQueue(snapshot api.JobQueueSnapshot) error {
	if outputJSON {
		return output.WriteSuccessJSON(os.Stdout, output.SuccessEnvelope(map[string]any{"queue": snapshot}))
	}
	if !snapshot.ReasonsAvailable {
		fmt.Println(i18n.T("job_queue_reasons_unavailable"))
	}
	if len(snapshot.Jobs) == 0 {
		fmt.Println(i18n.T("job_queue_empty"))
		return nil
	}

	const row = "%s %s %s %s %s %s %s\n"
	fmt.Printf(row,
		i18nPad("table_job_name", 34), i18nPad("job_queue_table_account", 18),
		i18nPad("table_owner", 16), i18nPad("table_phase", 12),
		i18nPad("job_queue_table_wait", 12), i18nPad("table_resources", 28), i18n.T("table_reason"))
	for _, job := range snapshot.Jobs {
		wait := max(snapshot.ObservedAt.Sub(job.CreatedAt), 0).Truncate(time.Second)
		fmt.Printf(row,
			pad(job.JobName, 34), pad(emptyDash(job.Account), 18),
			pad(emptyDash(job.UserInfo.Username), 16), pad(job.Phase, 12),
			pad(wait.String(), 12), pad(formatResources(job.Resources), 28), queueReasonLabel(job.Reason))
	}
	return nil
}

func queueReasonLabel(reason string) string {
	if reason == "" {
		return "-"
	}
	key := "job_queue_reason_" + reason
	if label := i18n.T(key); label != key {
		return label
	}
	return reason
}

func init() {
	jobQueueCmd.Flags().Bool("mine", false, "Show only your queued jobs")
	adminJobQueueCmd.Flags().Uint("account", 0, "Filter by numeric account ID")
	jobCmd.AddCommand(jobQueueCmd)
	adminJobCmd.AddCommand(adminJobQueueCmd)
}
