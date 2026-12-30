package main

import (
	"strings"
	"testing"
	"time"
)

func find(t *testing.T, rep Report, agent, kind string) (Agent, Method) {
	t.Helper()
	for _, a := range rep.Agents {
		if a.Agent != agent {
			continue
		}
		for _, m := range a.SignIn {
			if m.Kind == kind {
				return a, m
			}
		}
		return a, Method{}
	}
	t.Fatalf("no agent %s", agent)
	return Agent{}, Method{}
}

func TestBuild(t *testing.T) {
	now := time.Date(2027, 1, 10, 5, 0, 0, 0, time.UTC)
	at := now.Add(-time.Hour).Format(time.RFC3339)
	installs := []installResult{
		{Agent: "claude", Track: "tested", Version: "2.1.358", Outcome: "ok", At: at},
		{Agent: "gemini", Track: "tested", Outcome: "missing_prerequisite", Missing: []string{"node", "npm"}, At: at},
		{Agent: "kimi", Track: "tested", Outcome: "ok", At: at},
		{Agent: "kimi", Track: "tested", Outcome: "missing_prerequisite", Missing: []string{"node>=24.15.0"}, At: at},
	}
	logins := []loginResult{
		{Agent: "claude", Track: "tested", Method: "subscription-oauth", Outcome: "ok", Host: "claude.ai", At: at},
		{Agent: "claude", Track: "newest", Method: "subscription-oauth", Outcome: "changed", Reason: "link_not_allowed", At: at},
		{Agent: "codex", Track: "tested", Method: "subscription-oauth", Outcome: "couldnt_check", Reason: "network", At: at},
	}
	old := &Report{Agents: []Agent{{Agent: "codex", SignIn: []Method{{Kind: "subscription-oauth", LastReal: now.Add(-8 * 24 * time.Hour).Format(time.RFC3339)}}}}}
	rep := build(now, "1", installs, logins, old)

	a, m := find(t, rep, "claude", "subscription-oauth")
	if a.Install.Checks["tested"].Outcome != "ok" || a.Install.How != "native installer" {
		t.Errorf("claude install %+v", a.Install)
	}
	if m.How != "link_paste_code" || m.Proven != "starts_nightly" || m.Stale || m.LastReal != at {
		t.Errorf("claude method %+v", m)
	}
	if _, tok := find(t, rep, "claude", "subscription-token"); tok.How != "env_var" || tok.NoTerminal != "yes" || tok.Proven != "recorded" {
		t.Errorf("claude token %+v", tok)
	}
	// codex: couldnt_check does not count; the previous check is 8 days old.
	if _, m := find(t, rep, "codex", "subscription-oauth"); !m.Stale || m.How != "link_enter_code" {
		t.Errorf("codex method %+v", m)
	}
	g, _ := find(t, rep, "gemini", "")
	if g.Install.Checks["tested"].Outcome != "missing_prerequisite" {
		t.Errorf("gemini install %+v", g.Install.Checks)
	}

	k, _ := find(t, rep, "kimi", "")
	if k.Install.Checks["tested"].Outcome != "ok" {
		t.Errorf("kimi: a real result must win over missing_prerequisite: %+v", k.Install.Checks["tested"])
	}

	att := attention(rep)
	for _, want := range []string{
		"warning (newest release, before the tested version is raised): claude sign-in subscription-oauth (newest)",
		"no real check for 7 nights: codex sign-in subscription-oauth",
	} {
		if !strings.Contains(att, want) {
			t.Errorf("attention lacks %q:\n%s", want, att)
		}
	}
	if strings.Contains(att, "affects people now") {
		t.Errorf("nothing on the tested version changed:\n%s", att)
	}
	md := markdown(rep)
	for _, want := range []string{"## Claude Code (`claude`)", "link, then paste a code back", "`CLAUDE_CODE_OAUTH_TOKEN`", "missing_prerequisite"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q", want)
		}
	}
}
