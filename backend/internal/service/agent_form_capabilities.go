package service

import (
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"
)

//go:embed agent_form_capabilities.json
var agentFormCapabilityJSON []byte

type agentFormCapability struct {
	ID          string `json:"id"`
	Route       string `json:"route"`
	InPlaceOnly bool   `json:"inPlaceOnly"`
}

var agentFormCapabilities = loadAgentFormCapabilities()

func loadAgentFormCapabilities() map[string]agentFormCapability {
	var contract struct {
		Forms map[string]agentFormCapability `json:"forms"`
	}
	if err := json.Unmarshal(agentFormCapabilityJSON, &contract); err != nil {
		panic(err) // Checked-in form contract, synchronized and tested across the three components.
	}
	forms := make(map[string]agentFormCapability, len(contract.Forms))
	for _, form := range contract.Forms {
		forms[form.ID] = form
	}
	return forms
}

func (f agentFormCapability) matches(path string) bool {
	path = strings.TrimSuffix(path, "/")
	if prefix, dynamic := strings.CutSuffix(f.Route, "$id"); dynamic {
		id, matching := strings.CutPrefix(path, prefix)
		value, err := strconv.ParseUint(id, 10, 32)
		return matching && err == nil && value > 0
	}
	return path == f.Route
}
