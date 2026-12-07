package service

import (
	"context"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/monitor"
)

const (
	agentWorkloadPodLimit    = 16
	agentLogLimitBytes       = 32 * 1024
	agentLogExcerptLimit     = 12
	AgentEvidenceAvailable   = "available"
	agentEvidenceUnavailable = "unavailable"
)

type AgentJobMetrics struct {
	JobName       string               `json:"jobName"`
	Source        string               `json:"source"`
	ObservedAt    time.Time            `json:"observedAt"`
	From          *time.Time           `json:"from,omitempty"`
	To            *time.Time           `json:"to,omitempty"`
	Status        string               `json:"status"`
	Requests      map[string]string    `json:"jobRequests"`
	Profile       *monitor.ProfileData `json:"profile,omitempty"`
	Trend         *monitor.MetricTrend `json:"trend,omitempty"`
	Pods          []string             `json:"pods,omitempty"`
	Truncated     bool                 `json:"truncated"`
	NetworkShared bool                 `json:"networkShared,omitempty"`
}

type AgentJobMetricOptions struct {
	Pod       string
	Window    time.Duration
	FromStart bool
	Metrics   []string
}

func (s *AgentJobDiagnosticService) GetResourceMetrics(
	ctx context.Context, claims *AgentContextClaims, source monitor.PrometheusInterface,
	name string, options AgentJobMetricOptions,
) (*AgentJobMetrics, error) {
	job, err := s.getAuthorizedJob(ctx, claims.UserID, claims.AccountID, claims.IdentityScope, name)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	result := &AgentJobMetrics{
		JobName: job.JobName, Source: "Prometheus", ObservedAt: now, Status: agentEvidenceUnavailable,
		Requests: agentResourceStrings(job.Resources.Data()),
	}
	if useStoredAgentProfile(job, result, options) {
		return result, nil
	}
	if source == nil || job.RunningTimestamp.IsZero() {
		return result, nil
	}
	pods, truncated, err := s.agentJobPods(ctx, job, options.Pod)
	if err != nil {
		return nil, err
	}
	result.Truncated = truncated
	for i := range pods {
		result.Pods = append(result.Pods, pods[i].Name)
	}
	if len(result.Pods) == 0 {
		return result, nil
	}
	if options.Window == 0 {
		options.Window = 15 * time.Minute
	}
	start, end := agentMetricsWindow(job, now, options.Window, options.FromStart)
	result.From, result.To = &start, &end
	if len(options.Metrics) > 0 {
		return queryAgentJobTrend(ctx, source, result, pods, options.Metrics, start, end)
	}
	profile, err := source.QueryProfileDataContext(ctx, pods[0].Namespace, result.Pods, start, end)
	if err != nil {
		return nil, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "job monitoring query failed")
	}
	if profile != nil {
		result.Status, result.Profile = AgentEvidenceAvailable, profile
	}
	return result, nil
}

func queryAgentJobTrend(
	ctx context.Context, source monitor.PrometheusInterface, result *AgentJobMetrics,
	pods []v1.Pod, metrics []string, start, end time.Time,
) (*AgentJobMetrics, error) {
	coverageLimited := result.Truncated
	for i := range pods {
		if launched := pods[i].CreationTimestamp.Time; launched.After(start) {
			start, coverageLimited = launched, true
		}
	}
	if !end.After(start) {
		return result, nil
	}
	// Host-network Pods share interface counters with the node.
	hostNetwork := slices.ContainsFunc(pods, func(pod v1.Pod) bool { return pod.Spec.HostNetwork })
	if hostNetwork {
		requested := len(metrics)
		metrics = slices.DeleteFunc(slices.Clone(metrics), monitor.IsNetworkTrafficMetric)
		result.NetworkShared = requested != len(metrics)
		coverageLimited = coverageLimited || result.NetworkShared
		if len(metrics) == 0 {
			return result, nil
		}
	}
	trend, err := source.QueryJobMetricTrends(ctx, pods[0].Namespace, result.Pods, metrics, start, end)
	if errors.Is(err, monitor.ErrUnknownJobMetric) {
		return nil, bizerr.BadRequest.ParameterError.New("unknown job monitoring metric")
	}
	if err != nil {
		return nil, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "job monitoring query failed")
	}
	result.Trend, result.Status = trend, trend.Status
	result.From, result.To = &trend.From, &trend.To
	if coverageLimited && result.Status == AgentEvidenceAvailable {
		result.Status = monitor.MetricTrendPartial
	}
	return result, nil
}

func agentMetricsWindow(job *model.Job, now time.Time, window time.Duration, fromStart bool) (start, end time.Time) {
	end = now
	if !job.CompletedTimestamp.IsZero() && job.CompletedTimestamp.Before(now) {
		end = job.CompletedTimestamp
	}
	if fromStart {
		start = job.RunningTimestamp
		if firstWindow := start.Add(window); firstWindow.Before(end) {
			end = firstWindow
		}
		return start, end
	}
	start = end.Add(-window)
	if start.Before(job.RunningTimestamp) {
		start = job.RunningTimestamp
	}
	return start, end
}

func useStoredAgentProfile(job *model.Job, result *AgentJobMetrics, options AgentJobMetricOptions) bool {
	if options.Window != 0 || options.Pod != "" || options.FromStart || len(options.Metrics) != 0 {
		return false
	}
	if job.ProfileData == nil || job.ProfileData.Data() == nil {
		return false
	}
	result.Profile = job.ProfileData.Data()
	result.Source = "stored Crater job profile"
	result.Status = AgentEvidenceAvailable
	if !job.RunningTimestamp.IsZero() && !job.CompletedTimestamp.IsZero() {
		result.From, result.To = &job.RunningTimestamp, &job.CompletedTimestamp
	}
	return true
}

// A label locates candidate Pods. A matching Volcano Job owner UID proves the
// Pod belongs to the authorized job, including when a name has been reused.
func (s *AgentJobDiagnosticService) agentJobPods(
	ctx context.Context, job *model.Job, podName string,
) ([]v1.Pod, bool, error) {
	return s.agentJobPodsByPhase(ctx, job, podName, "")
}

func (s *AgentJobDiagnosticService) agentJobPodsByPhase(
	ctx context.Context, job *model.Job, podName string, phase v1.PodPhase,
) ([]v1.Pod, bool, error) {
	stored := job.Attributes.Data()
	if stored == nil || stored.Namespace == "" || stored.UID == "" || s.kubeClient == nil {
		return nil, false, nil
	}
	client := s.kubeClient.CoreV1().Pods(stored.Namespace)
	if podName != "" {
		pod, err := client.Get(ctx, podName, metav1.GetOptions{})
		switch {
		case apierrors.IsNotFound(err), err == nil && !agentPodOwnedBy(pod, stored):
			return nil, false, bizerr.NotFound.DataBaseNotFound.New("pod not found for the authorized job")
		case err != nil:
			return nil, false, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "pod lookup failed")
		default:
			return []v1.Pod{*pod}, false, nil
		}
	}
	selector := labels.SelectorFromSet(labels.Set{batch.JobNameKey: stored.Name}).String()
	options := metav1.ListOptions{LabelSelector: selector, Limit: agentWorkloadPodLimit}
	if phase != "" {
		options.FieldSelector = fields.OneTermEqualSelector("status.phase", string(phase)).String()
	}
	pods, err := client.List(ctx, options)
	if err != nil {
		return nil, false, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "job pod lookup failed")
	}
	items := slices.DeleteFunc(pods.Items, func(pod v1.Pod) bool { return !agentPodOwnedBy(&pod, stored) })
	return items[:min(len(items), agentWorkloadPodLimit)], pods.Continue != "" || len(items) > agentWorkloadPodLimit, nil
}

func agentPodOwnedBy(pod *v1.Pod, job *batch.Job) bool {
	if job.UID == "" || pod.Namespace != job.Namespace {
		return false
	}
	owner := metav1.GetControllerOf(pod)
	return owner != nil && owner.UID == job.UID && owner.Kind == "Job" && owner.Name == job.Name
}

type AgentJobLogs struct {
	JobName    string            `json:"jobName"`
	Pod        string            `json:"pod,omitempty"`
	Container  string            `json:"container,omitempty"`
	Source     string            `json:"source"`
	ObservedAt time.Time         `json:"observedAt"`
	Status     string            `json:"status"`
	Previous   bool              `json:"previous"`
	LineLimit  int64             `json:"lineLimit"`
	Since      *time.Time        `json:"since,omitempty"`
	Until      *time.Time        `json:"until,omitempty"`
	Filtered   bool              `json:"filtered"`
	Matched    int               `json:"matched"`
	Truncated  bool              `json:"truncated"`
	Lines      int               `json:"lines"`
	Findings   map[string]int    `json:"findings,omitempty"`
	Excerpts   []agentLogExcerpt `json:"excerpts,omitempty"`
}

type agentLogExcerpt struct {
	Line     int    `json:"windowLine"`
	Category string `json:"category"`
	Text     string `json:"text"`
}

type AgentJobLogOptions struct {
	Pod, Container string
	TailLines      int64
	SinceSeconds   int64
	Since, Until   *time.Time
	Keyword        string
	Previous       bool
}

func (s *AgentJobDiagnosticService) GetLogs(
	ctx context.Context, claims *AgentContextClaims, name string, options *AgentJobLogOptions,
) (*AgentJobLogs, error) {
	job, err := s.getAuthorizedJob(ctx, claims.UserID, claims.AccountID, claims.IdentityScope, name)
	if err != nil {
		return nil, err
	}
	pods, truncated, err := s.agentJobPods(ctx, job, options.Pod)
	if err != nil {
		return nil, err
	}
	result := &AgentJobLogs{
		JobName: job.JobName, Source: "Kubernetes pod logs (redacted diagnostic excerpts)",
		ObservedAt: time.Now(), Status: agentEvidenceUnavailable, Previous: options.Previous, LineLimit: options.TailLines,
		Since: options.Since, Until: options.Until, Filtered: strings.TrimSpace(options.Keyword) != "",
	}
	if len(pods) == 0 {
		return result, nil
	}
	if len(pods) != 1 || truncated {
		return nil, bizerr.BadRequest.ParameterError.New("select a specific pod for this job")
	}
	pod := &pods[0]
	container, err := agentLogContainer(pod, options.Container)
	if err != nil {
		return nil, err
	}
	result.Pod, result.Container = pod.Name, container
	byteLimit := int64(agentLogLimitBytes + 1)
	request := &v1.PodLogOptions{
		Container: container, TailLines: &options.TailLines, Previous: options.Previous, LimitBytes: &byteLimit,
	}
	if options.SinceSeconds > 0 {
		request.SinceSeconds = &options.SinceSeconds
		from := result.ObservedAt.Add(-time.Duration(options.SinceSeconds) * time.Second)
		result.Since = &from
	}
	if options.Since != nil {
		request.SinceTime = &metav1.Time{Time: *options.Since}
	}
	if options.Until != nil {
		// Kubernetes has no end-time filter. Read forward from the start and
		// apply the upper bound in Go inside the same byte and row limits.
		request.Timestamps = true
		request.TailLines = nil
	}
	logs, err := s.kubeClient.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, request).Stream(ctx)
	if err != nil {
		return nil, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "job log window could not be read")
	}
	defer logs.Close()
	content, err := io.ReadAll(io.LimitReader(logs, byteLimit))
	if err != nil {
		return nil, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "job log window could not be read")
	}
	result.Status = AgentEvidenceAvailable
	result.Truncated = len(content) >= agentLogLimitBytes
	stats := summarizeAgentLogWindow(string(content[:min(len(content), agentLogLimitBytes)]), options)
	result.Lines, result.Matched, result.Findings = stats.lines, stats.matched, stats.findings
	result.Excerpts = stats.excerpts
	result.Truncated = result.Truncated || stats.limited || (options.Until == nil && int64(stats.lines) >= options.TailLines)
	return result, nil
}

func agentLogContainer(pod *v1.Pod, name string) (string, error) {
	if name == "" && len(pod.Spec.Containers) == 1 {
		return pod.Spec.Containers[0].Name, nil
	}
	for _, containers := range [][]v1.Container{pod.Spec.Containers, pod.Spec.InitContainers} {
		for i := range containers {
			if containers[i].Name == name {
				return name, nil
			}
		}
	}
	return "", bizerr.BadRequest.ParameterError.New("select a container belonging to the job pod")
}

type agentLogStats struct {
	lines, matched int
	findings       map[string]int
	excerpts       []agentLogExcerpt
	limited        bool
}

func summarizeAgentLogWindow(raw string, options *AgentJobLogOptions) agentLogStats {
	stats := agentLogStats{findings: make(map[string]int)}
	keyword := strings.ToLower(strings.TrimSpace(options.Keyword))
	for rawLine := range strings.SplitSeq(raw, "\n") {
		line, valid := agentLogLineWithinWindow(rawLine, options)
		if !valid {
			continue
		}
		if int64(stats.lines) >= options.TailLines {
			stats.limited = true
			break
		}
		stats.lines++
		category, excerpt := projectAgentLogLine(line)
		if category == "" || keyword != "" && !strings.Contains(strings.ToLower(category+" "+excerpt), keyword) {
			continue
		}
		stats.matched++
		stats.findings[category]++
		if len(stats.excerpts) == agentLogExcerptLimit {
			copy(stats.excerpts, stats.excerpts[1:])
			stats.excerpts = stats.excerpts[:agentLogExcerptLimit-1]
			stats.limited = true
		}
		stats.excerpts = append(stats.excerpts, agentLogExcerpt{Line: stats.lines, Category: category, Text: excerpt})
	}
	return stats
}

var (
	agentTracebackFrame = regexp.MustCompile(`^\s*File "(?:[^"]*/)?([A-Za-z0-9_][A-Za-z0-9_.-]{0,79}\.py)", line ([0-9]{1,7})(?:, in .*|\s*)$`)
	agentMissingModule  = regexp.MustCompile(`^\s*ModuleNotFoundError: No module named '([A-Za-z_][A-Za-z0-9_.]{0,79})'\s*$`)
	agentMissingFile    = regexp.MustCompile(
		`^\s*FileNotFoundError: \[Errno 2\] No such file or directory: '(?:[^']*/)?([A-Za-z0-9_][A-Za-z0-9_.-]{0,79})'\s*$`,
	)
	agentPythonError = regexp.MustCompile(`^\s*(ValueError|TypeError|ImportError|RuntimeError|IndexError):`)
)

// Project known diagnostic fields only. Arbitrary log messages, source code
// lines and directories can all contain credentials, even without any label.
func projectAgentLogLine(line string) (category, excerpt string) {
	if frame := agentTracebackFrame.FindStringSubmatch(line); frame != nil {
		return "python_traceback", "File " + quoteAgentLogIdentifier(frame[1]) + ", line " + frame[2]
	}
	if module := agentMissingModule.FindStringSubmatch(line); module != nil {
		return "module_not_found", "ModuleNotFoundError: No module named " + quoteAgentLogIdentifier(module[1])
	}
	if file := agentMissingFile.FindStringSubmatch(line); file != nil {
		return "file_not_found", "FileNotFoundError: No such file or directory: " + quoteAgentLogIdentifier(file[1])
	}
	lower := strings.ToLower(line)
	category = agentLogCategory(lower)
	switch category {
	case "nccl_failure":
		if strings.Contains(lower, "timed out") || strings.Contains(lower, "timeout") {
			return category, "NCCL communication timed out"
		}
		return category, "NCCL communication warning or error"
	case "python_exception":
		if match := agentPythonError.FindStringSubmatch(line); match != nil {
			return category, match[1]
		}
		return category, "Python exception"
	default:
		return category, agentDiagnosticLogText[category]
	}
}

// Projected identifiers are length-limited, but can still look like credentials.
func quoteAgentLogIdentifier(value string) string {
	if agentCredentialMarker.MatchString(value) {
		return strconv.Quote("[redacted]")
	}
	return strconv.Quote(value)
}

func agentLogLineWithinWindow(raw string, options *AgentJobLogOptions) (string, bool) {
	if options.Until == nil {
		return raw, strings.TrimSpace(raw) != ""
	}
	timestamp, line, present := strings.Cut(raw, " ")
	observedAt, err := time.Parse(time.RFC3339Nano, timestamp)
	if !present || err != nil || observedAt.After(*options.Until) ||
		(options.Since != nil && observedAt.Before(*options.Since)) {
		return "", false
	}
	return line, strings.TrimSpace(line) != ""
}

var agentDiagnosticLogText = map[string]string{
	"gpu_out_of_memory":  "CUDA out of memory",
	"host_memory_error":  "Memory allocation failure",
	"out_of_memory":      "Memory allocation failure",
	"module_not_found":   "ModuleNotFoundError",
	"file_not_found":     "FileNotFoundError",
	"permission_denied":  "Permission denied",
	"connection_refused": "Connection refused",
	"python_traceback":   "Traceback (most recent call last)",
	"error":              "Application log error",
}

func agentLogCategory(line string) string {
	if strings.Contains(line, "nccl") && (strings.Contains(line, "warn") ||
		strings.Contains(line, "error") || strings.Contains(line, "timeout") || strings.Contains(line, "timed out")) {
		return "nccl_failure"
	}
	for _, pattern := range agentLogPatterns {
		if strings.Contains(line, pattern.marker) {
			return pattern.category
		}
	}
	return ""
}

var agentLogPatterns = []struct{ marker, category string }{
	{"cuda out of memory", "gpu_out_of_memory"},
	{"cuda error: out of memory", "gpu_out_of_memory"},
	{"torch.cuda.outofmemoryerror", "gpu_out_of_memory"},
	{"oom-kill", "host_memory_error"},
	{"cannot allocate memory", "host_memory_error"},
	{"memoryerror:", "host_memory_error"},
	{"out of memory", "out_of_memory"},
	{"outofmemoryerror", "out_of_memory"},
	{"modulenotfounderror", "module_not_found"},
	{"filenotfounderror", "file_not_found"},
	{"permission denied", "permission_denied"},
	{"connection refused", "connection_refused"},
	{"traceback (most recent call last)", "python_traceback"},
	{"valueerror:", "python_exception"},
	{"typeerror:", "python_exception"},
	{"importerror:", "python_exception"},
	{"runtimeerror:", "python_exception"},
	{"indexerror:", "python_exception"},
	{"error", "error"},
}
