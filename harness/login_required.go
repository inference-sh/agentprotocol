package harness

import (
	"errors"
	"fmt"
)

// ErrLoginRequired matches (errors.Is) a run that failed because the agent
// has no login, or its login or token was rejected.
var ErrLoginRequired = errors.New("agent is not signed in or its login expired")

// LoginRequiredError is a run that failed for want of a working login.
// EnvVar names the variable the agent signed in with, when one was set
// ("CLAUDE_CODE_OAUTH_TOKEN"), and is empty for a saved login; it is never
// the value. A rejected variable usually wins over a saved login, so
// signing in on the machine does not fix it.
type LoginRequiredError struct {
	Agent  string
	EnvVar string
}

func (e *LoginRequiredError) Error() string {
	if e.EnvVar != "" {
		return fmt.Sprintf("%s: %s was rejected (%s)", e.Agent, e.EnvVar, ErrLoginRequired)
	}
	return fmt.Sprintf("%s: %s", e.Agent, ErrLoginRequired)
}

func (e *LoginRequiredError) Is(target error) bool { return target == ErrLoginRequired }

// CredentialEnvInUse returns the name of the variable in env (falling back
// to the process environment) that the agent would sign in with, or "" when
// none is set and it uses its saved login. Only measured KeyEnv variables
// count: codex's app-server ignores OPENAI_API_KEY and CODEX_API_KEY.
// Pay-per-use API keys are reported before subscription tokens.
func CredentialEnvInUse(name string, env []string) string {
	h, ok := All[name]
	if !ok {
		return ""
	}
	for _, kind := range []AuthKind{AuthAPIKey, AuthSubscriptionToken} {
		for _, m := range h.Auth.Methods {
			if m.Kind != kind {
				continue
			}
			for _, v := range m.KeyEnv {
				if lookupEnv(env, v) != "" {
					return v
				}
			}
		}
	}
	return ""
}
