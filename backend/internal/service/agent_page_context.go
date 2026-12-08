package service

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/google/uuid"

	"github.com/raids-lab/crater/internal/bizerr"
)

const (
	agentMaximumContextFields     = 64
	agentMaximumContextText       = 512
	agentMaximumContextValueBytes = 8 << 10
	agentMaximumContextTotalBytes = 32 << 10
	agentMaximumOptionBytes       = 256 << 10
	agentMaximumOptionsPerField   = 512
	agentMaximumOptionTags        = 16
	agentMaximumOptionTagLength   = 64
)

var validAgentActions = map[string]struct{}{
	"choose-job-type":        {},
	"choose-template":        {},
	"assist-form":            {},
	"find-platform-resource": {},
	"recreate-job":           {},
	"diagnose-job":           {},
}

var validAgentFieldTypes = map[string]struct{}{
	"string":                   {},
	"number":                   {},
	"boolean":                  {},
	"string-array":             {},
	"option-array":             {},
	"volume-mount-array":       {},
	"forward-array":            {},
	"env-array":                {},
	"script":                   {},
	"tensorboard-source-array": {},
}

type AgentPageContext struct {
	Route    string                `json:"route"`
	Action   string                `json:"action"`
	Title    string                `json:"title"`
	Prompt   string                `json:"prompt"`
	Form     *AgentFormContext     `json:"form,omitempty"`
	Resource *AgentResourceContext `json:"resource,omitempty"`
}

// AgentResourceContext describes the current page resource without granting
// the runtime access to arbitrary platform data. Authorization remains in the
// dedicated backend diagnostic endpoints.
type AgentResourceContext struct {
	Kind    string `json:"kind"`
	JobName string `json:"jobName"`
	Status  string `json:"status,omitempty"`
	JobType string `json:"jobType,omitempty"`
}

type AgentFormContext struct {
	InstanceID        string                        `json:"instanceId"`
	CapabilityID      string                        `json:"capabilityId"`
	SchemaVersion     uint                          `json:"schemaVersion"`
	Title             string                        `json:"title"`
	Fields            []AgentFormFieldDescriptor    `json:"fields"`
	CurrentValues     map[string]json.RawMessage    `json:"currentValues"`
	DefaultValuePaths []string                      `json:"defaultValuePaths,omitempty"`
	Options           map[string]AgentFormOptionSet `json:"options,omitempty"`
	Feedback          *AgentFormFeedback            `json:"feedback,omitempty"`
}

type AgentFormOptionSet struct {
	Items   []AgentFormOption `json:"items"`
	Total   int               `json:"total"`
	HasMore bool              `json:"hasMore,omitempty"`
	Status  string            `json:"status,omitempty"`
}

type AgentFormOption struct {
	Value string   `json:"value"`
	Label string   `json:"label"`
	Tags  []string `json:"tags,omitempty"`
}

type AgentFormFieldDescriptor struct {
	Path         string                     `json:"path"`
	Label        string                     `json:"label"`
	ValueType    string                     `json:"valueType"`
	Description  string                     `json:"description,omitempty"`
	UsageGuide   string                     `json:"usageGuide,omitempty"`
	Examples     []string                   `json:"examples,omitempty"`
	Constraints  *AgentFormFieldConstraints `json:"constraints,omitempty"`
	Dependencies string                     `json:"dependencies,omitempty"`
}

// AgentFormFieldConstraints describes the page's field validation for guidance.
type AgentFormFieldConstraints struct {
	Minimum *float64 `json:"minimum,omitempty"`
	Maximum *float64 `json:"maximum,omitempty"`
	Integer bool     `json:"integer,omitempty"`
	Unit    string   `json:"unit,omitempty"`
	Format  string   `json:"format,omitempty"`
}

func ValidateAgentPageContext(context *AgentPageContext, identity AgentIdentity) error {
	if context == nil {
		return nil
	}
	context.Route = strings.TrimSpace(context.Route)
	context.Action = strings.TrimSpace(context.Action)
	context.Title = strings.TrimSpace(context.Title)
	context.Prompt = strings.TrimSpace(context.Prompt)
	expectedPrefix := "/portal/"
	if identity == AgentIdentityAdmin {
		expectedPrefix = "/admin/"
	}
	if !strings.HasPrefix(context.Route, expectedPrefix) || len(context.Route) > agentMaximumContextText {
		return bizerr.BadRequest.ParameterError.New("Agent page route is invalid")
	}
	if _, valid := validAgentActions[context.Action]; !valid {
		return bizerr.BadRequest.ParameterError.New("Agent page action is invalid")
	}
	if context.Title == "" || agentTextLength(context.Title) > agentMaximumContextText ||
		context.Prompt == "" || agentTextLength(context.Prompt) > agentMaximumContextText {
		return bizerr.BadRequest.ParameterError.New("Agent page description is invalid")
	}
	if context.Action == "diagnose-job" && context.Resource == nil {
		return bizerr.BadRequest.ParameterError.New("Agent diagnostic resource is required")
	}
	if err := validateAgentPageForm(context.Form, context.Route); err != nil {
		return err
	}
	if context.Resource != nil {
		return validateAgentResourceContext(context.Resource)
	}
	return nil
}

func validateAgentPageForm(form *AgentFormContext, route string) error {
	if form == nil {
		return nil
	}
	if err := validateAgentFormContext(form); err != nil {
		return err
	}
	capability, known := agentFormCapabilities[form.CapabilityID]
	if !known || form.SchemaVersion != 1 || !capability.matches(route) {
		return bizerr.BadRequest.ParameterError.New("Agent form is not registered for this page")
	}
	return nil
}

func validateAgentResourceContext(resource *AgentResourceContext) error {
	resource.Kind = strings.TrimSpace(resource.Kind)
	resource.JobName = strings.TrimSpace(resource.JobName)
	resource.Status = strings.TrimSpace(resource.Status)
	resource.JobType = strings.TrimSpace(resource.JobType)
	if resource.Kind != "job" || resource.JobName == "" || len(resource.JobName) > agentMaximumContextText ||
		len(resource.Status) > agentMaximumContextText || len(resource.JobType) > agentMaximumContextText {
		return bizerr.BadRequest.ParameterError.New("Agent page resource is invalid")
	}
	return nil
}

func validateAgentFormContext(form *AgentFormContext) error {
	if _, err := uuid.Parse(form.InstanceID); err != nil {
		return bizerr.BadRequest.ParameterError.New("Agent form instance is invalid")
	}
	form.CapabilityID = strings.TrimSpace(form.CapabilityID)
	form.Title = strings.TrimSpace(form.Title)
	if !validAgentFormHeader(form) {
		return bizerr.BadRequest.ParameterError.New("Agent form capability is invalid")
	}
	paths := make(map[string]struct{}, len(form.Fields))
	for index := range form.Fields {
		field := &form.Fields[index]
		field.Path = strings.TrimSpace(field.Path)
		field.Label = strings.TrimSpace(field.Label)
		field.Description = strings.TrimSpace(field.Description)
		if !validAgentFormField(field) {
			return bizerr.BadRequest.ParameterError.New("Agent form field is invalid")
		}
		if _, duplicate := paths[field.Path]; duplicate {
			return bizerr.BadRequest.ParameterError.New("Agent form field is duplicated")
		}
		paths[field.Path] = struct{}{}
		if field.ValueType == "env-array" || field.ValueType == "script" {
			delete(form.CurrentValues, field.Path)
		}
	}
	if err := validateAgentCurrentValues(form.CurrentValues, paths); err != nil {
		return err
	}
	omitSensitiveApprovalReason(form)
	if err := validateAgentFormOptions(form.Options, paths); err != nil {
		return err
	}
	omitUnsafeAgentImageReferences(form)
	if err := validateAgentDefaultValuePaths(form); err != nil {
		return err
	}
	return validateAgentFormFeedback(form.Feedback, paths)
}

func omitUnsafeAgentImageReferences(form *AgentFormContext) {
	for i := range form.Fields {
		path := form.Fields[i].Path
		if !strings.HasSuffix(path, ".image.imageLink") {
			continue
		}
		if raw, exists := form.CurrentValues[path]; exists {
			var ref string
			if json.Unmarshal(raw, &ref) != nil || AgentImageReference(ref) == "" {
				delete(form.CurrentValues, path)
			}
		}
		if set, exists := form.Options[path]; exists {
			retained := set.Items[:0]
			for _, option := range set.Items {
				if AgentImageReference(option.Value) != "" {
					retained = append(retained, option)
				}
			}
			set.Total -= len(set.Items) - len(retained)
			set.Items = retained
			form.Options[path] = set
		}
	}
}

func validateAgentDefaultValuePaths(form *AgentFormContext) error {
	if len(form.DefaultValuePaths) > agentMaximumContextFields {
		return bizerr.BadRequest.ParameterError.New("Agent form default value paths are invalid")
	}
	seen := make(map[string]struct{}, len(form.DefaultValuePaths))
	retained := form.DefaultValuePaths[:0]
	for _, path := range form.DefaultValuePaths {
		if _, duplicate := seen[path]; duplicate {
			return bizerr.BadRequest.ParameterError.New("Agent form default value paths are invalid")
		}
		seen[path] = struct{}{}
		// Current values may have been removed above, including sensitive text.
		if _, present := form.CurrentValues[path]; present {
			retained = append(retained, path)
		}
	}
	form.DefaultValuePaths = retained
	return nil
}

func validateAgentFormOptions(options map[string]AgentFormOptionSet, paths map[string]struct{}) error {
	encoded, err := json.Marshal(options)
	if err != nil || len(encoded) > agentMaximumOptionBytes {
		return bizerr.BadRequest.ParameterError.New("Agent form options are too large")
	}
	for path, set := range options {
		if _, allowed := paths[path]; !allowed || len(set.Items) > agentMaximumOptionsPerField || set.Total < len(set.Items) {
			return bizerr.BadRequest.ParameterError.New("Agent form options are invalid")
		}
		if set.Status != "" && ((set.Status != "loading" && set.Status != "error") || set.Total != 0 || set.HasMore) {
			return bizerr.BadRequest.ParameterError.New("Agent form option status is invalid")
		}
		seen := make(map[string]struct{}, len(set.Items))
		for _, option := range set.Items {
			if !validAgentFormOption(option) {
				return bizerr.BadRequest.ParameterError.New("Agent form option is invalid")
			}
			if _, duplicate := seen[option.Value]; duplicate {
				return bizerr.BadRequest.ParameterError.New("Agent form option is duplicated")
			}
			seen[option.Value] = struct{}{}
		}
	}
	return nil
}

func validAgentFormOption(option AgentFormOption) bool {
	if option.Value == "" || agentTextLength(option.Value) > agentMaximumContextText ||
		option.Label == "" || agentTextLength(option.Label) > agentMaximumContextText ||
		len(option.Tags) > agentMaximumOptionTags {
		return false
	}
	for _, tag := range option.Tags {
		if agentTextLength(tag) > agentMaximumOptionTagLength {
			return false
		}
	}
	return true
}

func validAgentFormHeader(form *AgentFormContext) bool {
	return form.CapabilityID != "" && len(form.CapabilityID) <= 128 && form.SchemaVersion > 0 &&
		form.Title != "" && agentTextLength(form.Title) <= agentMaximumContextText &&
		len(form.Fields) > 0 && len(form.Fields) <= agentMaximumContextFields
}

func validAgentFormField(field *AgentFormFieldDescriptor) bool {
	_, validType := validAgentFieldTypes[field.ValueType]
	return field.Path != "" && len(field.Path) <= 128 && field.Label != "" &&
		agentTextLength(field.Label) <= agentMaximumContextText &&
		agentTextLength(field.Description) <= agentMaximumContextText && validType &&
		validAgentFieldGuidance(field)
}

func validAgentFieldGuidance(field *AgentFormFieldDescriptor) bool {
	const maximumExamples, maximumExampleLength, maximumUnitLength = 4, 128, 64
	if agentTextLength(field.UsageGuide) > agentMaximumContextText ||
		agentTextLength(field.Dependencies) > agentMaximumContextText || len(field.Examples) > maximumExamples {
		return false
	}
	for _, example := range field.Examples {
		if agentTextLength(example) > maximumExampleLength {
			return false
		}
	}
	rules := field.Constraints
	return rules == nil ||
		(agentTextLength(rules.Unit) <= maximumUnitLength &&
			agentTextLength(rules.Format) <= agentMaximumContextText &&
			(rules.Minimum == nil || rules.Maximum == nil || *rules.Minimum <= *rules.Maximum))
}

// Match JavaScript string.length and Zod limits; payload budgets remain bytes.
func agentTextLength(value string) int {
	length := 0
	for _, r := range value {
		length += utf16.RuneLen(r)
	}
	return length
}

func validateAgentCurrentValues(
	currentValues map[string]json.RawMessage,
	paths map[string]struct{},
) error {
	totalBytes := 0
	for path, value := range currentValues {
		totalBytes += len(value)
		if _, allowed := paths[path]; !allowed || !json.Valid(value) ||
			len(value) > agentMaximumContextValueBytes || totalBytes > agentMaximumContextTotalBytes {
			return bizerr.BadRequest.ParameterError.New("Agent form current value is invalid")
		}
	}
	return nil
}

var agentCredentialMarker = regexp.MustCompile(
	`(?i)(sk-[a-z0-9_-]{10,}|(?:gh[pousr]|github_pat|hf)_[a-z0-9_]{10,}|eyJ[a-z0-9_-]{10,}\.[a-z0-9_-]+\.[a-z0-9_-]+|` +
		`(?:password|secret|token|api[ _-]?key|access[ _-]?key|authorization|密码|密钥|凭据|令牌)\s*[:=：]|bearer\s+[a-z0-9_-]{10,})`,
)

func omitSensitiveApprovalReason(form *AgentFormContext) {
	if form.CapabilityID != "approval.job-request" && form.CapabilityID != "approval.order-edit" {
		return
	}
	var reason string
	if raw, present := form.CurrentValues["reason"]; present &&
		(json.Unmarshal(raw, &reason) != nil || agentCredentialMarker.MatchString(reason)) {
		delete(form.CurrentValues, "reason")
	}
}
