//go:build agent

package service

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestAgentFormOptionsUseJavaScriptTextLimits(t *testing.T) {
	for _, text := range []string{strings.Repeat("中", 200), strings.Repeat("中", 512), strings.Repeat("😀", 256)} {
		if !validAgentFormOption(AgentFormOption{Value: "image", Label: text, Tags: []string{strings.Repeat("中", 64)}}) {
			t.Fatal("valid Unicode option rejected")
		}
	}
	for _, text := range []string{strings.Repeat("a", 513), strings.Repeat("中", 513), strings.Repeat("😀", 257)} {
		if validAgentFormOption(AgentFormOption{Value: "image", Label: text}) {
			t.Fatal("oversized option accepted")
		}
	}
}

func TestValidateAgentPageContextIdentityRoute(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		identity AgentIdentity
		route    string
		wantErr  bool
	}{
		{name: "user portal", identity: AgentIdentityUser, route: "/portal/jobs/inter"},
		{name: "user admin denied", identity: AgentIdentityUser, route: "/admin/jobs", wantErr: true},
		{name: "admin admin", identity: AgentIdentityAdmin, route: "/admin/jobs"},
		{name: "admin portal denied", identity: AgentIdentityAdmin, route: "/portal/jobs/inter", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			context := &AgentPageContext{
				Route:  test.route,
				Action: "assist-form",
				Title:  "Agent",
				Prompt: "help",
			}
			err := ValidateAgentPageContext(context, test.identity)
			if test.wantErr && err == nil {
				t.Fatal("ValidateAgentPageContext() error = nil, want error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("ValidateAgentPageContext() error = %v", err)
			}
		})
	}
}

func TestValidateAgentPageContextFormOptions(t *testing.T) {
	t.Parallel()
	context := &AgentPageContext{
		Route: "/portal/jobs/new/jupyter-job", Action: "assist-form", Title: "Jupyter", Prompt: "help",
		Form: &AgentFormContext{
			InstanceID: uuid.NewString(), CapabilityID: "job.jupyter", SchemaVersion: 1, Title: "Jupyter",
			Fields: []AgentFormFieldDescriptor{{Path: "task.resource.gpu.model", Label: "GPU", ValueType: "string"}},
			Options: map[string]AgentFormOptionSet{
				"task.resource.gpu.model": {
					Items: []AgentFormOption{{Value: "nvidia.com/v100-32gb", Label: "NVIDIA V100 32GB"}},
					Total: 1,
				},
			},
		},
	}
	if err := ValidateAgentPageContext(context, AgentIdentityUser); err != nil {
		t.Fatalf("valid options rejected: %v", err)
	}
	context.Form.Options["task.resource.gpu.model"] = AgentFormOptionSet{
		Items: []AgentFormOption{{Value: "nvidia.com/v100-32gb", Label: "V100"}}, Total: 0,
	}
	if err := ValidateAgentPageContext(context, AgentIdentityUser); err == nil {
		t.Fatal("truncated option total smaller than item count was accepted")
	}
}

func TestAgentFormFeedbackKeepsOnlyKnownReasons(t *testing.T) {
	t.Parallel()
	const logDir = "tensorboardLogDir"
	page := &AgentPageContext{
		Route: "/portal/jobs/new/jupyter-job", Action: "assist-form", Title: "Jupyter", Prompt: "help",
		Form: &AgentFormContext{
			InstanceID: uuid.NewString(), CapabilityID: "job.jupyter", SchemaVersion: 1, Title: "Jupyter",
			Fields: []AgentFormFieldDescriptor{
				{Path: logDir, Label: "Log directory", ValueType: "string"},
				{Path: "envs", Label: "Environment", ValueType: "env-array"},
			},
			CurrentValues: map[string]json.RawMessage{"envs": json.RawMessage(`[{"name":"FIXTURE","value":"raw"}]`)},
			Feedback: &AgentFormFeedback{
				FieldErrors: []AgentFormFieldError{{Path: logDir, Code: "absolute_path", Reason: "raw field error"}},
				Submission: &AgentFormSubmission{
					Status: "failed", Code: "admission_failed", BackendCode: 40905, Reason: "raw submission error",
				},
			},
		},
	}
	if err := ValidateAgentPageContext(page, AgentIdentityUser); err != nil {
		t.Fatal(err)
	}
	feedback := page.Form.Feedback
	if feedback.FieldErrors[0].Reason != agentFieldErrorReasons["absolute_path"] ||
		feedback.Submission.Reason != agentSubmissionReasons["admission_failed"] ||
		feedback.Submission.BackendCode != 40905 || len(page.Form.CurrentValues) != 0 {
		t.Fatal("form context did not preserve only structured validation feedback")
	}
	feedback.FieldErrors[0].Path = "unregistered"
	if err := ValidateAgentPageContext(page, AgentIdentityUser); err == nil {
		t.Fatal("form feedback accepted an unregistered field")
	}
}

func TestValidateAgentPageContextOmitsUnsafeImageReferences(t *testing.T) {
	t.Parallel()
	const path = "task.image.imageLink"
	const safe = "registry.example.invalid/training:stable"
	ref := url.URL{Scheme: "https", Host: "registry.example.invalid", Path: "/private", User: url.UserPassword("fixture", "dummy")}
	unsafe := ref.String()
	page := &AgentPageContext{
		Route: "/portal/jobs/new/jupyter-job", Action: "assist-form", Title: "Jupyter", Prompt: "help",
		Form: &AgentFormContext{
			InstanceID: uuid.NewString(), CapabilityID: "job.jupyter", SchemaVersion: 1, Title: "Jupyter",
			Fields:            []AgentFormFieldDescriptor{{Path: path, Label: "Image", ValueType: "string"}},
			CurrentValues:     map[string]json.RawMessage{path: json.RawMessage(`"` + unsafe + `"`)},
			DefaultValuePaths: []string{path},
			Options: map[string]AgentFormOptionSet{
				path: {Items: []AgentFormOption{{Value: unsafe, Label: unsafe}, {Value: safe, Label: safe}}, Total: 2},
			},
		},
	}
	if err := ValidateAgentPageContext(page, AgentIdentityUser); err != nil {
		t.Fatal(err)
	}
	if len(page.Form.CurrentValues) != 0 || len(page.Form.DefaultValuePaths) != 0 {
		t.Fatal("unsafe selected image was retained")
	}
	if set := page.Form.Options[path]; set.Total != 1 || len(set.Items) != 1 || set.Items[0].Value != safe {
		t.Fatal("only the valid image option should remain")
	}
}

func TestAgentFormGuidancePreservesLegacyAndRedactsSensitiveDefaults(t *testing.T) {
	t.Parallel()
	const cpu, env = "worker.resource.cpu", "envs"
	minimum := 0.0
	form := &AgentFormContext{
		InstanceID: uuid.NewString(), CapabilityID: "job.pytorch-ddp", SchemaVersion: 1, Title: "DDP",
		Fields: []AgentFormFieldDescriptor{
			{
				Path: cpu, Label: "CPU", ValueType: "number", UsageGuide: strings.Repeat("😀", 256),
				Examples: []string{"4"}, Dependencies: "Per worker",
				Constraints: &AgentFormFieldConstraints{Minimum: &minimum, Integer: true, Unit: "cores"},
			},
			{Path: env, Label: "Environment", ValueType: "env-array"},
			{Path: "worker.command", Label: "Command", ValueType: "script"},
		},
		CurrentValues: map[string]json.RawMessage{
			cpu: json.RawMessage(`4`), env: json.RawMessage(`[{"name":"TEST_SECRET","value":"isolated"}]`),
			"worker.command": json.RawMessage(`"private command"`),
		},
		DefaultValuePaths: []string{cpu, env, "worker.command"},
		Options:           map[string]AgentFormOptionSet{cpu: {Status: "loading"}},
	}
	if err := validateAgentFormContext(form); err != nil {
		t.Fatalf("valid form guidance: %v", err)
	}
	if len(form.CurrentValues) != 1 || !slices.Equal(form.DefaultValuePaths, []string{cpu}) {
		t.Fatalf("expected only CPU in current and default values, got paths %v", form.DefaultValuePaths)
	}

	form.Fields[0].UsageGuide += "a"
	if err := validateAgentFormContext(form); err == nil {
		t.Fatal("oversized usage guidance was accepted")
	}
	form.Fields[0].UsageGuide = ""
	form.Options[cpu] = AgentFormOptionSet{Status: "error", HasMore: true}
	if err := validateAgentFormContext(form); err == nil {
		t.Fatal("unavailable options advertised an additional page")
	}
	form.Fields[0] = AgentFormFieldDescriptor{Path: cpu, Label: "CPU", ValueType: "number"}
	form.DefaultValuePaths, form.Options = nil, nil
	if err := validateAgentFormContext(form); err != nil {
		t.Fatalf("legacy form guidance rejected: %v", err)
	}
}
