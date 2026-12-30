package driver

import (
	"encoding/json"

	"github.com/inference-sh/agentprotocol/harness"
	ap "github.com/inference-sh/agentprotocol/model"
)

// LoginRequired returns a *harness.LoginRequiredError (errors.Is
// harness.ErrLoginRequired) when ev is an error event for a turn that failed
// because the agent named agent has no working login, and nil otherwise.
// The caller can then offer harness.StartLogin and retry, or, when EnvVar
// is set, say that the variable was rejected.
func LoginRequired(agent string, ev ap.AgentEvent) error {
	if ev.Type != ap.AgentEventError {
		return nil
	}
	var p ap.ErrorPayload
	if json.Unmarshal(ev.Payload, &p) != nil || p.Code != ap.ErrorCodeLoginRequired {
		return nil
	}
	return &harness.LoginRequiredError{Agent: agent, EnvVar: p.EnvVar}
}
