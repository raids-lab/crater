package cmd

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"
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
	return writeJobQueue(snapshot, false)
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
	return writeJobQueue(snapshot, true)
}

func writeJobQueue(snapshot api.JobQueueSnapshot, showAccountID bool) error {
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

	rows := make([][7]string, 1, len(snapshot.Jobs)+1)
	rows[0] = [7]string{
		i18n.T("table_job_name"), i18n.T("job_queue_table_account"), i18n.T("table_owner"),
		i18n.T("table_phase"), i18n.T("job_queue_table_wait"), i18n.T("table_resources"), i18n.T("table_reason"),
	}
	for _, job := range snapshot.Jobs {
		account := output.EscapeTerminalControls(emptyDash(job.Account))
		if showAccountID {
			account = fmt.Sprintf("%s (%d)", account, job.AccountID)
		}
		rows = append(rows, [7]string{
			output.EscapeTerminalControls(job.JobName),
			account,
			output.EscapeTerminalControls(emptyDash(job.UserInfo.Username)),
			output.EscapeTerminalControls(job.Phase),
			formatQueueWait(snapshot.ObservedAt, job.CreatedAt),
			output.EscapeTerminalControls(formatResources(job.Resources)),
			output.EscapeTerminalControls(queueReasonLabel(job.Reason)),
		})
	}
	var widths [6]int
	for _, row := range rows {
		for column := range widths {
			widths[column] = max(widths[column], runewidth.StringWidth(row[column]))
		}
	}
	for _, row := range rows {
		for column, width := range widths {
			row[column] = i18n.PadRight(row[column], width)
		}
		fmt.Println(strings.Join(row[:], "  "))
	}
	return nil
}

func formatQueueWait(observedAt, createdAt time.Time) string {
	if createdAt.IsZero() {
		return "-"
	}
	return max(observedAt.Sub(createdAt), 0).Truncate(time.Second).String()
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
