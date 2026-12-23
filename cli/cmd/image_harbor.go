// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/raids-lab/crater/cli/internal/api"
	"github.com/raids-lab/crater/cli/internal/clierror"
	"github.com/raids-lab/crater/cli/internal/completion"
	"github.com/raids-lab/crater/cli/internal/i18n"
	"github.com/raids-lab/crater/cli/internal/output"
	"github.com/raids-lab/crater/cli/internal/version"
	"github.com/raids-lab/crater/cli/pkg/errorcodes"
)

var harborDigestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

func requireHarborImageAPI(client *api.Client) error {
	info, err := client.GetCompatibility()
	if err != nil {
		var request *api.RequestError
		if !errors.As(err, &request) || request.HTTPStatus != http.StatusNotFound {
			return cliErrFromAPI(err)
		}
	}
	if info != nil && info.VersionsReported && info.APIVersion >= version.HarborImageAPIVersion {
		return nil
	}
	return &clierror.Error{
		Category: errorcodes.CategoryAPI,
		Code:     errorcodes.ErrAPIVersionMismatch,
		Message:  i18n.T("image_harbor_requires_api", version.HarborImageAPIVersion),
	}
}

func harborImageClient() (*api.Client, error) {
	client, err := activeAPIClient()
	if err != nil {
		return nil, err
	}
	return client, requireHarborImageAPI(client)
}

func registerHarborImageCommands() {
	listCmd := &cobra.Command{Use: "ls", Short: "List Harbor image versions", Args: noArgs, RunE: runHarborImageList}
	listCmd.Flags().String("repository", "", "Filter by repository name within the project")
	addListPaginationFlags(listCmd)

	importCmd := &cobra.Command{
		Use: "import <repository> <tag-or-digest>", Short: "Register a Harbor version in the image list",
		Args: exactArgs(2, "repository", "tag-or-digest"), RunE: runHarborImageImport,
	}
	importCmd.Flags().String("type", "custom", "Image task type")
	importCmd.Flags().String("description", "", "Description")
	importCmd.Flags().String("tags", "", "Comma-separated classification tags")
	importCmd.Flags().String("archs", "", "Architectures to use when Harbor has no architecture data")
	completion.RegisterFlagValue([]string{"image", "harbor", "import"}, "type", staticValueCompleter(imageTaskWriteTypes, nil))
	completion.RegisterFlagValue([]string{"image", "harbor", "import"}, "archs", staticValueCompleter(imageArchitectures, nil))

	deleteCmd := &cobra.Command{
		Use: "delete <repository> <digest>", Short: "Delete a Harbor version and all its tags",
		Args: exactArgs(2, "repository", "digest"), RunE: runHarborImageDelete,
	}
	deleteCmd.Flags().BoolP("yes", "y", false, "Confirm deletion of the version and all its tags")
	imageHarborCmd.AddCommand(listCmd, importCmd, deleteCmd)
}

func runHarborImageList(cmd *cobra.Command, _ []string) error {
	options, err := readListPaginationOptions(cmd)
	if err != nil {
		return err
	}
	client, err := harborImageClient()
	if err != nil {
		return err
	}
	inventory, err := client.ListHarborImages()
	if err != nil {
		return cliErrFromAPI(err)
	}
	repository, _ := cmd.Flags().GetString("repository")
	if repository != "" {
		inventory.Images = slices.DeleteFunc(inventory.Images, func(image api.HarborImage) bool {
			return image.Repository != repository
		})
	}
	page := paginateList(inventory.Images, options)
	if outputJSON {
		payload := listPagePayload("images", page, options.AllPages)
		payload["registry"] = inventory.Registry
		payload["project"] = inventory.Project
		return output.WriteSuccessJSON(os.Stdout, output.SuccessEnvelope(payload))
	}
	fmt.Printf("%s: %s/%s\n", i18n.T("image_output_project"), inventory.Registry, inventory.Project)
	table := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, strings.Join([]string{
		i18n.T("image_harbor_repository"), i18n.T("image_harbor_tags"), i18n.T("image_harbor_digest"),
		i18n.T("table_arch"), i18n.T("file_table_size"), i18n.T("image_harbor_pushed_at"), i18n.T("image_harbor_registrations"),
	}, "\t"))
	for _, image := range page.Items {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%.2f GiB\t%s\t%d\n", image.Repository,
			emptyDash(strings.Join(image.Tags, ", ")), image.Digest, emptyDash(strings.Join(image.Architectures, ", ")), float64(image.Size)/(1<<30),
			image.PushedAt.Format(time.RFC3339), len(image.Registrations))
	}
	if err := table.Flush(); err != nil {
		return err
	}
	printListPageSummary(page, options.AllPages)
	return nil
}

func runHarborImageImport(cmd *cobra.Command, args []string) error {
	taskType, _ := cmd.Flags().GetString("type")
	if err := validateEnum("type", taskType, imageTaskWriteTypes); err != nil {
		return err
	}
	client, err := harborImageClient()
	if err != nil {
		return err
	}
	inventory, err := client.ListHarborImages()
	if err != nil {
		return cliErrFromAPI(err)
	}
	repository, reference := args[0], args[1]
	for _, image := range inventory.Images {
		if image.Repository != repository || (image.Digest != reference && !slices.Contains(image.Tags, reference)) {
			continue
		}
		separator := ":"
		if reference == image.Digest {
			separator = "@"
		}
		description, _ := cmd.Flags().GetString("description")
		if description == "" {
			description = repository
		}
		return writeImageMessage(client.UploadImage(api.ImageUploadRequest{
			ImageLink: inventory.Registry + "/" + inventory.Project + "/" + repository + separator + reference,
			TaskType:  taskType, Description: description, Tags: csvFlag(cmd, "tags"), Archs: csvFlag(cmd, "archs"),
			HarborVersion: &image.HarborVersionTarget,
		}))
	}
	return errUsageFromIssues([]usageIssue{invalidIssue("tag-or-digest", i18n.T("image_harbor_version_missing", reference, repository))})
}

func runHarborImageDelete(cmd *cobra.Command, args []string) error {
	if !harborDigestPattern.MatchString(args[1]) {
		return errUsageFromIssues([]usageIssue{invalidIssue("digest", i18n.T("image_harbor_invalid_digest"))})
	}
	if err := requireYes(cmd); err != nil {
		return err
	}
	client, err := harborImageClient()
	if err != nil {
		return err
	}
	return writeImageMessage(client.DeleteHarborVersion(api.HarborVersionTarget{Repository: args[0], Digest: args[1]}))
}
