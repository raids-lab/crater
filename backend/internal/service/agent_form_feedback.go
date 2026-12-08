package service

import "github.com/raids-lab/crater/internal/bizerr"

const agentMaximumFieldErrors = 16

// AgentFormFeedback carries bounded page validation and the latest submit state.
type AgentFormFeedback struct {
	FieldErrors []AgentFormFieldError `json:"fieldErrors,omitempty"`
	Submission  *AgentFormSubmission  `json:"submission,omitempty"`
}

type AgentFormFieldError struct {
	Path   string `json:"path"`
	Code   string `json:"code"`
	Reason string `json:"reason,omitempty"`
}

type AgentFormSubmission struct {
	Status      string `json:"status"`
	Code        string `json:"code,omitempty"`
	BackendCode int    `json:"backendCode,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

var agentFieldErrorReasons = map[string]string{
	"required":       "Enter a value.",
	"below_minimum":  "The value or its length is below the allowed minimum.",
	"above_maximum":  "The value or its length exceeds the allowed maximum.",
	"invalid_type":   "The field expects a different value type.",
	"invalid_format": "The value does not match the required format.",
	"invalid_option": "The selected value is not one of the allowed options.",
	"absolute_path":  "Enter an absolute log directory path or leave the field empty to use the job default.",
	"node_required":  "Choose at least one node while node selection is enabled.",
	"invalid_field":  "The page rejected this field. Check its constraints and the error shown in the form.",
}

var agentSubmissionReasons = map[string]string{
	"billing_blocked":   "The platform blocked submission at the billing precheck.",
	"admission_failed":  "The platform rejected the job during admission checks.",
	"permission_denied": "The active identity does not have permission to submit this request.",
	"invalid_request":   "The server rejected the submitted parameters.",
	"request_failed":    "The submission did not succeed. The page did not provide a shareable cause.",
}

func validateAgentFormFeedback(feedback *AgentFormFeedback, paths map[string]struct{}) error {
	if feedback == nil {
		return nil
	}
	if len(feedback.FieldErrors) > agentMaximumFieldErrors {
		return bizerr.BadRequest.ParameterError.New("Agent form feedback has too many fields")
	}
	seen := make(map[string]struct{}, len(feedback.FieldErrors))
	for i := range feedback.FieldErrors {
		issue := &feedback.FieldErrors[i]
		reason, known := agentFieldErrorReasons[issue.Code]
		_, registered := paths[issue.Path]
		_, duplicate := seen[issue.Path]
		if !known || !registered || duplicate {
			return bizerr.BadRequest.ParameterError.New("Agent form field feedback is invalid")
		}
		// Keep structured reasons independent of the form's raw error messages.
		issue.Reason = reason
		seen[issue.Path] = struct{}{}
	}
	if feedback.Submission == nil {
		return nil
	}
	submission := feedback.Submission
	switch submission.Status {
	case "pending", "succeeded":
		submission.Code = ""
		submission.BackendCode = 0
		submission.Reason = ""
	case "failed":
		reason, ok := agentSubmissionReasons[submission.Code]
		if !ok || submission.BackendCode < 0 || submission.BackendCode > 999999 {
			return bizerr.BadRequest.ParameterError.New("Agent form submission feedback is invalid")
		}
		submission.Reason = reason
	default:
		return bizerr.BadRequest.ParameterError.New("Agent form submission state is invalid")
	}
	return nil
}
