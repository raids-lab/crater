package modeldataset

import "strings"

// DownloadOOMMessage is recorded when the download container is OOMKilled.
const DownloadOOMMessage = "Download failed: out of memory (OOMKilled). Try again later or contact an admin to raise the job memory limit."

// downloadFailureRule maps log keywords to a concise, actionable reason.
type downloadFailureRule struct {
	keywords []string
	reason   string
	code     string
}

// downloadFailureRules are evaluated in order; the first matching rule wins.
var downloadFailureRules = []downloadFailureRule{
	{
		code:     "storage_quota_exceeded",
		keywords: []string{"disk quota exceeded", "storage quota exceeded"},
		reason:   "Download failed: storage quota exceeded.",
	},
	{
		code:     "revision_not_found",
		keywords: []string{"revision_not_found"},
		reason:   "Download failed: the requested revision does not exist. Check the source branches or leave revision empty to use its default.",
	},
	{
		code:     "upstream_gated",
		keywords: []string{"gated", "awaiting a review", "access to model", "you must be authenticated"},
		reason:   "Download failed: this repository is gated and requires authorization/login on the source site.",
	},
	{
		code:     "upstream_access_denied",
		keywords: []string{"http 401", "http 403", "401 client error", "403 client error", "unauthorized", "forbidden"},
		reason:   "Download failed: access denied (401/403). The repository may be private or require a token.",
	},
	{
		code:     "upstream_not_found",
		keywords: []string{"http 404", "404 client error", "repository not found", "revision not found"},
		reason: "Download failed: repository or revision not found (404). " +
			"Check the selected source, repository name, and revision. " +
			"If the resource is available from another source, switch source and try again.",
	},
	{
		code:     "storage_full",
		keywords: []string{"no space left"},
		reason:   "Download failed: no space left on the storage volume.",
	},
	{
		code:     "network_error",
		keywords: []string{"timed out", "timeout", "connection reset", "temporary failure in name resolution", "max retries exceeded"},
		reason:   "Download failed: network error while reaching the source. Try again later.",
	},
}

// DownloadFailureFromLogs returns a code and fixed message for a known failure.
func DownloadFailureFromLogs(logs string) (code, message string) {
	lower := strings.ToLower(logs)
	for _, rule := range downloadFailureRules {
		for _, keyword := range rule.keywords {
			if strings.Contains(lower, keyword) {
				return rule.code, rule.reason
			}
		}
	}
	return "", ""
}

// DownloadFailureFromMessage recognizes the fixed messages saved by the reconciler.
// The fallback message may contain a raw log line, so only exact matches are valid.
func DownloadFailureFromMessage(message string) string {
	if message == DownloadOOMMessage {
		return "container_out_of_memory"
	}
	for _, rule := range downloadFailureRules {
		if message == rule.reason {
			return rule.code
		}
	}
	return ""
}
