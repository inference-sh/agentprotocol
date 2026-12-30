// Command agentreport writes the agents report: for every agent in the
// registry, how it installs and every way it signs in, with what the
// nightly last measured. It reads the registry (harness.All), the night's
// userinstall and userlogin results, and the previous report, whose
// last-checked dates it carries forward.
//
//	agentreport -results DIR [-prev agents.json] -json agents.json -md agents.md [-summary FILE] [-run ID]
//
// DIR holds userinstall results (install-*.json, one object each) and
// userlogin results (login-*.json, an array each), at any depth.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/inference-sh/agentprotocol/harness"
)

// StaleAfter is how long a sign-in method may go without a real check
// (ok or changed; couldnt_check does not count) before the report flags it.
const StaleAfter = 7 * 24 * time.Hour

// Report is agents.json.
type Report struct {
	Generated string  `json:"generated"`
	Run       string  `json:"run,omitempty"`
	Agents    []Agent `json:"agents"`
}

// Agent is one agent's row.
type Agent struct {
	Agent   string  `json:"agent"`
	Name    string  `json:"name"`
	Vendor  string  `json:"vendor,omitempty"`
	Install Install `json:"install"`
	Status  *Status `json:"status_check,omitempty"`
	// AccountEnv is the variable that selects which account the agent
	// uses (Auth.AccountDirEnv).
	AccountEnv string   `json:"account_env,omitempty"`
	SignIn     []Method `json:"sign_in"`
}

// Install is how harness.InstallAgent installs the agent and what the
// nightly saw.
type Install struct {
	// How: native installer, GitHub release, npm, pip, vendor script, or
	// none.
	How       string            `json:"how"`
	Needs     []string          `json:"needs,omitempty"`
	PlainUser bool              `json:"plain_user"` // installs under $HOME with no root
	Tested    string            `json:"tested_version,omitempty"`
	Checks    map[string]*Check `json:"checks,omitempty"` // by track: tested, newest
}

// Status is how being signed in is checked.
type Status struct {
	Command []string `json:"command,omitempty"`
	Cheap   bool     `json:"cheap"`
	Files   []string `json:"login_files,omitempty"`
}

// Method is one way to sign in.
type Method struct {
	Kind string `json:"kind"`
	// How: link_paste_code, link_enter_code, link_elsewhere, env_var,
	// agent_screen, browser_same_machine.
	How     string   `json:"how"`
	Plan    string   `json:"plan,omitempty"`
	Command []string `json:"command,omitempty"`
	EnvVars []string `json:"env_vars,omitempty"`
	// NoTerminal: works without a terminal (no tty, as a service runs it):
	// yes, no, or unknown for a method nothing has measured that way.
	NoTerminal string `json:"works_without_terminal"`
	// Proven: recorded (measured once, by hand), starts_nightly (the
	// nightly starts it), completed (a real sign-in finished, on ProvenOn).
	Proven   string            `json:"proven"`
	ProvenOn string            `json:"proven_on,omitempty"`
	Checks   map[string]*Check `json:"checks,omitempty"`
	// LastReal is the last night it was really checked (ok or changed);
	// Stale when that is over StaleAfter ago, or never for a method the
	// nightly starts.
	LastReal string   `json:"last_real_check,omitempty"`
	Stale    bool     `json:"stale,omitempty"`
	Choices  []string `json:"choices,omitempty"`
}

// Check is one night's measurement.
type Check struct {
	Outcome string   `json:"outcome"`
	Reason  string   `json:"reason,omitempty"`
	Version string   `json:"version,omitempty"`
	Host    string   `json:"host,omitempty"`
	Missing []string `json:"missing,omitempty"`
	Image   string   `json:"image,omitempty"`
	At      string   `json:"at"`
}

type installResult struct {
	Agent, Track, Version, Image, Outcome, Reason, At string
	Missing                                           []string
}

type loginResult struct {
	Agent, Track, Version, Method, Choice, Outcome, Reason, Host, At string
}

func main() {
	results := flag.String("results", "", "directory of userinstall and userlogin results")
	prev := flag.String("prev", "", "previous agents.json")
	outJSON := flag.String("json", "", "write agents.json here")
	outMD := flag.String("md", "", "write agents.md here")
	summary := flag.String("summary", "", "append the attention list and table to this file")
	run := flag.String("run", "", "nightly run id")
	flag.Parse()

	var installs []installResult
	var logins []loginResult
	if *results != "" {
		filepath.WalkDir(*results, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".json") {
				return nil
			}
			b, _ := os.ReadFile(p)
			switch base := filepath.Base(p); {
			case strings.HasPrefix(base, "install-"):
				var r installResult
				if json.Unmarshal(b, &r) == nil && r.Agent != "" {
					installs = append(installs, r)
				}
			case strings.HasPrefix(base, "login-"):
				var rs []loginResult
				if json.Unmarshal(b, &rs) == nil {
					logins = append(logins, rs...)
				}
			}
			return nil
		})
	}
	var old *Report
	if *prev != "" {
		if b, err := os.ReadFile(*prev); err == nil {
			old = &Report{}
			if json.Unmarshal(b, old) != nil {
				old = nil
			}
		}
	}

	now := time.Now().UTC()
	rep := build(now, *run, installs, logins, old)
	md := markdown(rep)
	if *outJSON != "" {
		b, _ := json.MarshalIndent(rep, "", "  ")
		must(os.WriteFile(*outJSON, append(b, '\n'), 0o644))
	}
	if *outMD != "" {
		must(os.WriteFile(*outMD, []byte(md), 0o644))
	}
	if *summary != "" {
		f, err := os.OpenFile(*summary, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		must(err)
		fmt.Fprint(f, attention(rep), "\n", md)
		f.Close()
	}
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func build(now time.Time, run string, installs []installResult, logins []loginResult, old *Report) Report {
	rep := Report{Generated: now.Format(time.RFC3339), Run: run}
	names := make([]string, 0, len(harness.All))
	for n := range harness.All {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		h := harness.All[n]
		a := Agent{Agent: n, Name: harness.Display(n), Vendor: h.Vendor}
		if h.DisplayName != "" {
			a.Name = h.DisplayName
		}
		a.Install = installInfo(h)
		a.AccountEnv = h.Auth.AccountDirEnv
		for _, r := range installs {
			if r.Agent == n {
				if a.Install.Checks == nil {
					a.Install.Checks = map[string]*Check{}
				}
				// The same track can run on two images (gemini without and
				// with node): a real result wins over missing_prerequisite.
				if prev := a.Install.Checks[r.Track]; prev != nil && r.Outcome == "missing_prerequisite" && prev.Outcome != "missing_prerequisite" {
					continue
				}
				a.Install.Checks[r.Track] = &Check{Outcome: r.Outcome, Reason: r.Reason, Version: r.Version, Missing: r.Missing, Image: r.Image, At: r.At}
			}
		}
		if s := h.Auth.Status; s != nil {
			a.Status = &Status{Command: s.Cmd, Cheap: s.Cheap, Files: h.Auth.LoginFiles}
		} else if len(h.Auth.LoginFiles) > 0 {
			a.Status = &Status{Files: h.Auth.LoginFiles}
		}
		for _, m := range h.Auth.Methods {
			a.SignIn = append(a.SignIn, method(now, n, m, logins, old))
		}
		rep.Agents = append(rep.Agents, a)
	}
	return rep
}

func installInfo(h harness.Harness) (in Install) {
	in = Install{Tested: h.Tested.Max, PlainUser: true}
	defer func() {
		if needs := harness.AgentInstallNeeds(h.Name); len(needs) > 0 {
			in.Needs = needs
		}
	}()
	switch {
	case h.Name == "claude":
		in.How, in.Needs = "native installer", []string{"curl", "bash"}
	case h.Name == "codex":
		in.How, in.Needs = "GitHub release (sha256 pinned)", []string{"curl", "tar"}
	case len(h.InstallCmd) == 0:
		in.How, in.PlainUser = "none", false
	default:
		switch filepath.Base(h.InstallCmd[0]) {
		case "npm":
			in.How, in.Needs = "npm (--prefix ~/.local)", []string{"node", "npm"}
		case "pip", "pip3":
			in.How, in.Needs = "pip (--user)", []string{"python3", "pip"}
		default:
			in.How, in.Needs = "vendor script", []string{"curl"}
		}
	}
	return in
}

func method(now time.Time, agent string, m harness.AuthMethod, logins []loginResult, old *Report) Method {
	out := Method{Kind: string(m.Kind), Plan: m.Subscription, Command: m.Command, EnvVars: m.EnvVars, Proven: "recorded"}
	if out.Plan == "" && m.Note != "" && m.Kind == harness.AuthCloudSSO {
		out.Plan = m.Note
	}
	switch {
	case m.Headless == harness.HeadlessEnvToken:
		out.How, out.NoTerminal = "env_var", "yes"
	case len(m.Command) == 1:
		out.How, out.NoTerminal = "agent_screen", "no"
	case m.Headless == harness.HeadlessPasteToken:
		out.How = "link_paste_code"
	case m.Headless == harness.HeadlessDeviceCode:
		out.How = "link_enter_code"
	case m.Headless == harness.HeadlessBrowserElsewhere:
		out.How = "link_elsewhere"
	default:
		out.How, out.NoTerminal = "browser_same_machine", "no"
	}
	if out.NoTerminal == "" {
		out.NoTerminal = "unknown"
	}
	if m.Flow == nil {
		return out
	}
	// StartLogin runs every flow with pipes and no tty.
	out.Proven, out.NoTerminal = "starts_nightly", "yes"
	if m.Flow.ProvenOn != "" {
		out.Proven, out.ProvenOn = "completed", m.Flow.ProvenOn
	}
	for _, c := range m.Flow.Choices {
		out.Choices = append(out.Choices, c.ID)
	}
	for _, r := range logins {
		if r.Agent != agent || r.Method != string(m.Kind) {
			continue
		}
		if out.Checks == nil {
			out.Checks = map[string]*Check{}
		}
		key := r.Track
		if r.Choice != "" {
			key += "/" + r.Choice
		}
		out.Checks[key] = &Check{Outcome: r.Outcome, Reason: r.Reason, Version: r.Version, Host: r.Host, At: r.At}
		if r.Outcome != "couldnt_check" && r.At > out.LastReal {
			out.LastReal = r.At
		}
	}
	if out.LastReal == "" && old != nil {
		out.LastReal = previousLastReal(old, agent, out.Kind)
	}
	last, err := time.Parse(time.RFC3339, out.LastReal)
	out.Stale = err != nil || now.Sub(last) > StaleAfter
	return out
}

func previousLastReal(old *Report, agent, kind string) string {
	for _, a := range old.Agents {
		if a.Agent != agent {
			continue
		}
		for _, m := range a.SignIn {
			if m.Kind == kind {
				return m.LastReal
			}
		}
	}
	return ""
}

var howText = map[string]string{
	"link_paste_code":      "link, then paste a code back",
	"link_enter_code":      "link and a code to enter there",
	"link_elsewhere":       "link to open in a browser elsewhere",
	"env_var":              "token or key in a variable",
	"agent_screen":         "only inside the agent's own screen",
	"browser_same_machine": "needs a browser on the same machine",
}

func markdown(rep Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Agents: install and sign-in\n\nGenerated by `conformance/cmd/agentreport` from the registry and the nightly's `userinstall` and `userlogin` jobs")
	switch {
	case rep.Run == "":
	case strings.Trim(rep.Run, "0123456789") == "":
		fmt.Fprintf(&b, " (nightly [%s](https://github.com/inference-sh/agentprotocol/actions/runs/%s))", rep.Run, rep.Run)
	default:
		fmt.Fprintf(&b, " (%s run)", rep.Run)
	}
	fmt.Fprintf(&b, ", %s. Do not edit by hand; the same data is in `agents.json`.\n\n", rep.Generated[:10])
	b.WriteString("Proven: **recorded** = measured once by hand, never run end to end; **starts nightly** = the nightly starts it up to the link and code every night, but no sign-in is completed; **completed** = a real sign-in finished with a real account, on the date shown.\n\n")
	for _, a := range rep.Agents {
		fmt.Fprintf(&b, "## %s (`%s`)\n\n", a.Name, a.Agent)
		in := a.Install
		fmt.Fprintf(&b, "Install: %s", in.How)
		if in.PlainUser {
			b.WriteString(", as a plain user with no sudo")
		}
		if len(in.Needs) > 0 {
			fmt.Fprintf(&b, ", needs %s", strings.Join(in.Needs, ", "))
			if strings.HasPrefix(in.How, "npm") {
				b.WriteString(" (and the node or bun version its npm package's engines field names, checked at install)")
			}
		}
		if in.Tested != "" {
			fmt.Fprintf(&b, "; tested %s", in.Tested)
		}
		for _, track := range []string{"tested", "newest"} {
			if c := in.Checks[track]; c != nil {
				fmt.Fprintf(&b, "; %s: %s", track, checkText(c))
			}
		}
		b.WriteString(".")
		if a.Status != nil && len(a.Status.Command) > 0 {
			fmt.Fprintf(&b, " Signed-in check: `%s`", strings.Join(a.Status.Command, " "))
			if a.Status.Cheap {
				b.WriteString(" (cheap)")
			}
			b.WriteString(".")
		} else if a.Status != nil {
			fmt.Fprintf(&b, " Signed-in check: login file %s exists.", strings.Join(a.Status.Files, ", "))
		} else {
			b.WriteString(" Signed-in check: none.")
		}
		if a.AccountEnv != "" {
			fmt.Fprintf(&b, " Account selector: `%s`.", a.AccountEnv)
		}
		b.WriteString("\n\n")
		if len(a.SignIn) == 0 {
			b.WriteString("No sign-in recorded.\n\n")
			continue
		}
		b.WriteString("| how | plan | command or variable | no terminal | proven | last checked |\n|---|---|---|---|---|---|\n")
		for _, m := range a.SignIn {
			cmd := "`" + strings.Join(m.Command, " ") + "`"
			if m.How == "env_var" && len(m.EnvVars) > 0 {
				cmd = "`" + strings.Join(m.EnvVars, "`, `") + "`"
			} else if len(m.Command) == 0 {
				cmd = ""
			}
			proven := strings.ReplaceAll(m.Proven, "_", " ")
			if m.ProvenOn != "" {
				proven += " (" + m.ProvenOn + ")"
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n", howText[m.How], esc(m.Plan), esc(cmd), m.NoTerminal, proven, lastText(m))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func checkText(c *Check) string {
	s := c.Outcome
	if c.Reason != "" && c.Reason != c.Outcome {
		s += " (" + c.Reason + ")"
	}
	if len(c.Missing) > 0 {
		s += " " + strings.Join(c.Missing, ", ")
	}
	if c.Version != "" {
		s += " on " + c.Version
	}
	return s
}

func lastText(m Method) string {
	if m.Proven == "recorded" {
		return "not run by the nightly"
	}
	var parts []string
	keys := make([]string, 0, len(m.Checks))
	for k := range m.Checks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		parts = append(parts, k+": "+checkText(m.Checks[k]))
	}
	s := strings.Join(parts, "; ")
	if m.LastReal != "" {
		s += " (last real check " + m.LastReal[:10] + ")"
	}
	if m.Stale {
		s += " **no real check for 7 nights**"
	}
	return s
}

// attention lists what needs a person: a changed flow on the tested version
// (people are affected now), on the newest (a warning before the tested
// version is raised), failed installs, and stale methods.
func attention(rep Report) string {
	var now, warn, stale []string
	for _, a := range rep.Agents {
		for track, c := range a.Install.Checks {
			if c.Outcome == "failed" {
				line := fmt.Sprintf("%s install (%s): %s", a.Agent, track, checkText(c))
				if track == "tested" {
					now = append(now, line)
				} else {
					warn = append(warn, line)
				}
			}
		}
		for _, m := range a.SignIn {
			for key, c := range m.Checks {
				if c.Outcome != "changed" {
					continue
				}
				line := fmt.Sprintf("%s sign-in %s (%s): %s", a.Agent, m.Kind, key, checkText(c))
				if strings.HasPrefix(key, "tested") {
					now = append(now, line)
				} else {
					warn = append(warn, line)
				}
			}
			if m.Stale && m.Proven != "recorded" {
				stale = append(stale, fmt.Sprintf("%s sign-in %s", a.Agent, m.Kind))
			}
		}
	}
	sort.Strings(now)
	sort.Strings(warn)
	sort.Strings(stale)
	var b strings.Builder
	b.WriteString("## Needs attention\n\n")
	if len(now)+len(warn)+len(stale) == 0 {
		b.WriteString("Nothing.\n")
	}
	for _, l := range now {
		b.WriteString("- **affects people now** (tested version): " + l + "\n")
	}
	for _, l := range warn {
		b.WriteString("- warning (newest release, before the tested version is raised): " + l + "\n")
	}
	for _, l := range stale {
		b.WriteString("- no real check for 7 nights: " + l + "\n")
	}
	return b.String()
}

func esc(s string) string { return strings.ReplaceAll(s, "|", "\\|") }
