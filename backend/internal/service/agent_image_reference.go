package service

import "regexp"

var agentImageReference = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,511}(@sha256:[a-fA-F0-9]{64})?$")

// AgentImageReference allows registry image references and excludes URL userinfo.
func AgentImageReference(value string) string {
	if !agentImageReference.MatchString(value) {
		return ""
	}
	return value
}
