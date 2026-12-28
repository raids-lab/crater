//go:build agent

package service

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
)

func TestAgentLogCategoriesCoverTrainingFailures(t *testing.T) {
	cases := []struct{ log, finding string }{
		{"RuntimeError: CUDA out of memory. Tried to allocate 4 GiB.", "gpu_out_of_memory"},
		{"torch.cuda.OutOfMemoryError: CUDA alloc failed", "gpu_out_of_memory"},
		{"MemoryError: unable to allocate an array on host", "host_memory_error"},
		{"NCCL WARN NET/Socket : connection timed out", "nccl_failure"},
		{"torch.distributed.DistBackendError: NCCL error in all_reduce", "nccl_failure"},
		{"Traceback (most recent call last):", "python_traceback"},
		{"ValueError: dimension mismatch", "python_exception"},
		{"ModuleNotFoundError: No module named numpy", "module_not_found"},
		{"NCCL INFO communicator initialized", ""},
	}
	for _, tc := range cases {
		t.Run(tc.finding, func(t *testing.T) {
			if got := agentLogCategory(strings.ToLower(tc.log)); got != tc.finding {
				t.Fatalf("got category %q, want %q", got, tc.finding)
			}
		})
	}
}

func TestAgentLogWindowBoundsLiteralFiltering(t *testing.T) {
	start := time.Date(2026, time.December, 6, 1, 0, 0, 0, time.UTC)
	end := start.Add(time.Minute)
	raw := "2026-12-06T00:59:00Z worker-0 CUDA out of memory\n" +
		"2026-12-06T01:00:01Z worker-0 CUDA out of memory\n" +
		"2026-12-06T01:00:02Z worker-1 NCCL WARN timeout\n" +
		"2026-12-06T01:00:03Z ModuleNotFoundError: No module named 'trainer.utils'\n" +
		"2026-12-06T01:01:01Z worker-0 RuntimeError: should not count\n"
	got := summarizeAgentLogWindow(raw, &AgentJobLogOptions{Since: &start, Until: &end, Keyword: "Trainer.Utils", TailLines: 3})
	if got.lines != 3 || got.matched != 1 || len(got.findings) != 1 || got.findings["module_not_found"] != 1 ||
		!strings.Contains(got.excerpts[0].Text, "trainer.utils") {
		t.Fatalf("unexpected time and literal filter result: %+v", got)
	}
	got = summarizeAgentLogWindow(raw, &AgentJobLogOptions{Since: &start, Until: &end, TailLines: 1})
	if got.lines != 1 || !got.limited || got.findings["gpu_out_of_memory"] != 1 {
		t.Fatalf("unexpected line-bound result: %+v", got)
	}
}

func TestAgentLogRedactsProjectedIdentifiersBeforeFiltering(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, line, secret, category, want string
	}{
		{
			name: "traceback file", line: `File "/work/sk-fixture123456.py", line 42, in run`,
			secret: "sk-fixture123456", category: "python_traceback", want: `File "[redacted]", line 42`,
		},
		{
			name: "missing module", line: `ModuleNotFoundError: No module named 'github_pat_fixture_12345'`,
			secret: "github_pat_fixture_12345", category: "module_not_found", want: `ModuleNotFoundError: No module named "[redacted]"`,
		},
		{
			name: "missing file", line: `FileNotFoundError: [Errno 2] No such file or directory: '/work/ghp_fixture12345.csv'`,
			secret: "ghp_fixture12345", category: "file_not_found", want: `FileNotFoundError: No such file or directory: "[redacted]"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := summarizeAgentLogWindow(tc.line, &AgentJobLogOptions{TailLines: 1})
			if len(result.excerpts) != 1 || result.excerpts[0].Category != tc.category || result.excerpts[0].Text != tc.want {
				t.Fatalf("diagnostic excerpt = %+v, want %q in %q", result.excerpts, tc.want, tc.category)
			}
			filtered := summarizeAgentLogWindow(tc.line, &AgentJobLogOptions{TailLines: 1, Keyword: tc.secret})
			if filtered.matched != 0 {
				t.Fatal("a redacted identifier matched the keyword")
			}
		})
	}
	_, got := projectAgentLogLine(`File "/work/train_loop.py", line 10, in run`)
	if got != `File "train_loop.py", line 10` {
		t.Fatalf("ordinary traceback frame = %q, want the file and line", got)
	}
}

func TestAgentDiagnosisSeparatesKernelAndKubernetesEvidence(t *testing.T) {
	snapshot := &AgentJobDiagnosticSnapshot{
		Events: []AgentDiagnosticEvent{
			{Reason: "FailedMount", Message: "secret-value in arbitrary event text"},
			{Reason: "ErrImagePull", Message: "failed to pull image"},
			{Reason: "Evicted", Message: "node pressure"},
		},
		Terminations: []AgentDiagnosticTermination{
			{Reason: agentOOMKilled, ExitCode: 137},
			{Reason: "Error", ExitCode: 137},
		},
	}
	snapshot.Findings = buildAgentDiagnosticFindings(snapshot)
	seen := make(map[string]string)
	for _, finding := range snapshot.Findings {
		seen[finding.Code] = finding.Confidence
	}
	for _, key := range []string{"oom-killed", "volume-mount-failed", "image-pull-failed", "pod-evicted"} {
		if seen[key] != "confirmed" {
			t.Fatalf("missing confirmed Kubernetes evidence for %s: %v", key, seen)
		}
	}
	if seen["sigkill-exit"] == "confirmed" {
		t.Fatal("exit 137 without OOMKilled must not be reported as confirmed OOM")
	}
	payload, err := json.Marshal(snapshot)
	mustAgentTestNoError(t, err)
	if strings.Contains(string(payload), "secret-value") {
		t.Fatal("raw Kubernetes event text escaped the projection")
	}
}

func TestAgentPodProjectionKeepsPreviousTerminationPerContainer(t *testing.T) {
	containers := []v1.Container{
		{Name: "trainer", Image: "registry.example/pytorch:latest"},
		{Name: "logger", Image: "https://user:secret@example.test/repo"},
	}
	statuses := []v1.ContainerStatus{
		{Name: "trainer", RestartCount: 1, State: v1.ContainerState{Waiting: &v1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
			LastTerminationState: v1.ContainerState{Terminated: &v1.ContainerStateTerminated{Reason: agentOOMKilled, ExitCode: 137}}},
		{Name: "logger", Ready: true, State: v1.ContainerState{Running: &v1.ContainerStateRunning{}}},
	}
	values, truncated := projectAgentContainers(containers, statuses)
	if truncated || len(values) != 2 || values[0].PreviousReason != agentOOMKilled || values[0].PreviousExitCode == nil ||
		*values[0].PreviousExitCode != 137 || values[1].PreviousExitCode != nil || values[1].Image != "" {
		t.Fatalf("wrong instance evidence: %+v", values)
	}
}
