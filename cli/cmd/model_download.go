package cmd

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/raids-lab/crater/cli/internal/api"
	"github.com/raids-lab/crater/cli/internal/completion"
	"github.com/spf13/cobra"
)

var modelDownloadCmd = &cobra.Command{
	Use:   "model-download",
	Short: "View model and dataset downloads",
	Long:  "View model and dataset download records, details, and logs.",
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return errUnknownSubcommand(cmd, args[0])
		}
		return cmd.Help()
	},
}

var modelDownloadLsCmd = &cobra.Command{Use: "ls", Short: "List model downloads", Args: noArgs, RunE: runModelDownloadLs}
var modelDownloadGetCmd = &cobra.Command{Use: "get <id>", Short: "Get a model download", Args: exactArgs(1, "id"), RunE: runModelDownloadGet}
var modelDownloadLogsCmd = &cobra.Command{Use: "logs <id>", Short: "Show model download logs", Args: exactArgs(1, "id"), RunE: runModelDownloadLogs}
var adminModelDownloadCmd = &cobra.Command{Use: "model-download", Short: "View admin model and dataset downloads"}
var adminModelDownloadLsCmd = &cobra.Command{Use: "ls", Short: "List model downloads", Args: noArgs, RunE: runAdminModelDownloadLs}

func runModelDownloadLs(cmd *cobra.Command, _ []string) error {
	return runDownloadLs(cmd, nil)
}

func runAdminModelDownloadLs(cmd *cobra.Command, _ []string) error {
	options, err := readDownloadListOptions(cmd)
	if err != nil {
		return err
	}
	client, err := activeModelDownloadClient()
	if err != nil {
		return err
	}
	if options.AllPages && !cmd.Flags().Changed("page-size") {
		options.PageSize = maxCLIPageSize
	}
	if requiresLocalDownloadSearch(options.Search) {
		items, err := client.ListAdminDownloadCandidates(options.Category)
		if err != nil {
			return cliErrFromAPI(err)
		}
		search := strings.ToLower(options.Search)
		items = slices.DeleteFunc(items, func(item api.ModelDownloadResp) bool {
			return (options.Status != "" && item.Status != options.Status) || !strings.Contains(strings.ToLower(item.Name), search)
		})
		return writeListPage("downloads", paginateList(items, options.ListOptions), options.AllPages, printDownloadTable)
	}
	page, err := fetchDownloadList(options, client.ListAdminDownloadPage)
	if err != nil {
		return cliErrFromAPI(err)
	}
	return writeListPage("downloads", page.Page, options.AllPages, printDownloadTable)
}

// Repository names accepted by the backend are ASCII. Preserve the CLI's
// literal substring semantics when a query exceeds the API bound, contains a
// SQL LIKE metacharacter, or needs Go's Unicode case conversion.
func requiresLocalDownloadSearch(search string) bool {
	return len(search) > maxServerSearchRunes || strings.IndexFunc(search, func(r rune) bool {
		return r > unicode.MaxASCII || r == '%' || r == '_' || r == '\\'
	}) >= 0
}

func runModelDownloadGet(cmd *cobra.Command, args []string) error {
	id, err := requiredUintArg(args, "download_label_id", "id")
	if err != nil {
		return err
	}
	return runRawRead(cmd, rawReadSpec{PayloadKey: "download", Path: fmt.Sprintf("%s/%s", api.ModelDownloadListPath, api.UintPath(id)), Params: noParams, Table: printRawObject})
}

func runModelDownloadLogs(cmd *cobra.Command, args []string) error {
	id, err := requiredUintArg(args, "download_label_id", "id")
	if err != nil {
		return err
	}
	return runRawStringRead(cmd, fmt.Sprintf("%s/%s/logs", api.ModelDownloadListPath, api.UintPath(id)), nil, "logs")
}

func init() {
	addDownloadListFlags(modelDownloadLsCmd)
	addDownloadListFlags(adminModelDownloadLsCmd)
	completion.RegisterFlagValue([]string{"model-download", "ls"}, "category", staticValueCompleter(downloadCategories, nil))
	completion.RegisterFlagValue([]string{"model-download", "ls"}, "status", staticValueCompleter(downloadStatuses, nil))
	completion.RegisterFlagValue([]string{"admin", "model-download", "ls"}, "category", staticValueCompleter(downloadCategories, nil))
	completion.RegisterFlagValue([]string{"admin", "model-download", "ls"}, "status", staticValueCompleter(downloadStatuses, nil))
	modelDownloadCmd.AddCommand(modelDownloadLsCmd, modelDownloadGetCmd, modelDownloadLogsCmd)
	rootCmd.AddCommand(modelDownloadCmd)
	adminModelDownloadCmd.AddCommand(adminModelDownloadLsCmd)
	adminCmd.AddCommand(adminModelDownloadCmd)
}
