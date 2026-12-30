package harness

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeLoginAgent registers an agent whose sign-in is a shell script and
// whose status check reports logged in when $HOME/saved exists.
func fakeLoginAgent(t *testing.T, flow LoginFlow, script string) (name, home string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("sign-in scripts need sh")
	}
	name = "fakelogin-" + strings.ToLower(strings.NewReplacer("/", "-", " ", "-").Replace(t.Name()))
	flow.Cmd = []string{"sh", "-c", script}
	All[name] = Harness{Name: name, Binary: "sh", Auth: Auth{
		Methods: []AuthMethod{
			{Kind: AuthAPIKey, EnvVars: []string{"FAKE_API_KEY"}},
			{Kind: AuthSubscriptionOAuth, Subscription: "Fake Pro", Flow: &flow},
			{Kind: AuthSubscriptionToken, EnvVars: []string{"FAKE_TOKEN"}},
		},
		Status: &StatusCheck{
			// Logged in when a login was saved, or (as real agents do) when
			// FAKE_TOKEN is set: verify must not be fooled by the latter.
			Cmd:           []string{"sh", "-c", `if [ -f "$HOME/saved" ] || [ -n "$FAKE_TOKEN" ]; then echo yes; else echo no; exit 1; fi`},
			LoggedOutExit: 1, LoggedOutContains: "no", LoggedInExit: 0,
		},
	}}
	t.Cleanup(func() { delete(All, name) })
	return name, t.TempDir()
}

var pasteFlow = LoginFlow{
	URLPattern:   `visit:\s*(\S+)`,
	AllowedHosts: []string{"claude.com"},
	PasteCode:    true,
	Failures:     []LoginFailure{{Pattern: `code wasn't accepted`, Reason: LoginCodeRejected}},
}

const pasteScript = `printf 'Opening browser\nIf the browser did not open, visit: \033]8;;x\007https://claude.com/cai/oauth/authorize?code=true&state=s\nPaste code here if prompted > '
read code
if [ "$code" = "good-code#state" ]; then touch "$HOME/saved"; echo Login successful; exit 0; fi
echo "Login failed: That code wasn't accepted."; exit 1`

func start(t *testing.T, name, home string, env ...string) *Login {
	t.Helper()
	l, err := StartLogin(context.Background(), name, LoginOptions{Env: append([]string{"HOME=" + home}, env...)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Cancel() })
	return l
}

func prompt(t *testing.T, l *Login) LoginPrompt {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p, err := l.Prompt(ctx)
	if err != nil {
		t.Fatalf("prompt: %v (wait: %+v)", err, l.Wait(context.Background()))
	}
	return p
}

func wait(t *testing.T, l *Login) LoginResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return l.Wait(ctx)
}

func TestLoginPasteCodeSucceeds(t *testing.T) {
	name, home := fakeLoginAgent(t, pasteFlow, pasteScript)
	l := start(t, name, home)
	p := prompt(t, l)
	if p.URL != "https://claude.com/cai/oauth/authorize?code=true&state=s" || !p.NeedsCode || p.Code != "" {
		t.Fatalf("prompt %+v", p)
	}
	if err := l.Submit("  good-code#state \n"); err != nil {
		t.Fatal(err)
	}
	if err := l.Submit("good-code#state"); !errors.Is(err, ErrCodeSubmitted) && !errors.Is(err, ErrLoginNotActive) {
		t.Errorf("second submit: %v", err)
	}
	if r := wait(t, l); r != (LoginResult{State: LoginSucceeded}) {
		t.Errorf("result %+v", r)
	}
}

func TestLoginRejectedCode(t *testing.T) {
	// 2.1.358's layout: the link on the line after "visit:".
	name, home := fakeLoginAgent(t, pasteFlow, strings.Replace(pasteScript, `visit: \033]8;;x\007https://claude.com`, `visit:\nhttps://claude.com`, 1))
	l := start(t, name, home)
	prompt(t, l)
	if err := l.Submit("wrong"); err != nil {
		t.Fatal(err)
	}
	if r := wait(t, l); r != (LoginResult{State: LoginFailed, Reason: LoginCodeRejected}) {
		t.Errorf("result %+v", r)
	}
}

func TestLoginSubmitRefusesBadCodes(t *testing.T) {
	name, home := fakeLoginAgent(t, pasteFlow, pasteScript)
	l := start(t, name, home)
	prompt(t, l)
	for _, c := range []string{"", "   ", "a\nb", "a\x00b", "a\x1b[2Jb", strings.Repeat("x", 5000)} {
		if err := l.Submit(c); !errors.Is(err, ErrCodeInvalid) {
			t.Errorf("Submit(%q) = %v", c, err)
		}
	}
}

func TestLoginLinkMustBeAllowed(t *testing.T) {
	for _, link := range []string{
		"https://evil.example/cai/oauth",
		"http://claude.com/cai/oauth",
		"https://claude.com.evil.example/x",
		"https://user@claude.com/x",
		"https://claude.com:8443/x",
	} {
		name, home := fakeLoginAgent(t, pasteFlow, `echo "visit: `+link+`"; sleep 5`)
		l := start(t, name, home)
		if _, err := l.Prompt(context.Background()); !errors.Is(err, ErrLoginEnded) {
			t.Errorf("%s: prompt err %v", link, err)
		}
		if r := wait(t, l); r != (LoginResult{State: LoginFailed, Reason: LoginLinkNotAllowed}) {
			t.Errorf("%s: result %+v", link, r)
		}
	}
}

func TestLoginDeviceCode(t *testing.T) {
	flow := LoginFlow{
		URLPattern:   `(https://auth\.openai\.com/codex/device\S*)`,
		AllowedHosts: []string{"auth.openai.com"},
		CodePattern:  `one-time code[^\n]*\n\s*([A-Z0-9]{4}-[A-Z0-9]{4,6})\b`,
		Expires:      15 * time.Minute,
	}
	script := `printf '1. Open this link\n   https://auth.openai.com/codex/device\n\n'; sleep 0.2
printf '2. Enter this one-time code (expires in 15 minutes)\n   ABCD-EFGH1\n'; sleep 0.3; touch "$HOME/saved"`
	name, home := fakeLoginAgent(t, flow, script)
	l := start(t, name, home)
	p := prompt(t, l)
	if p.URL != "https://auth.openai.com/codex/device" || p.Code != "ABCD-EFGH1" || p.NeedsCode || p.ExpiresAt.IsZero() {
		t.Fatalf("prompt %+v", p)
	}
	if err := l.Submit("x"); !errors.Is(err, ErrNoCodeExpected) {
		t.Errorf("submit: %v", err)
	}
	if r := wait(t, l); r.State != LoginSucceeded {
		t.Errorf("result %+v", r)
	}
}

// A token in the environment neither reaches the sign-in nor counts as
// the saved login afterwards.
func TestLoginIgnoresEnvToken(t *testing.T) {
	name, home := fakeLoginAgent(t, pasteFlow, `[ -z "$FAKE_TOKEN$FAKE_API_KEY" ] || { echo "token leaked"; exit 9; }; echo "visit: https://claude.com/a"; read c; exit 0`)
	l := start(t, name, home, "FAKE_TOKEN=secret", "FAKE_API_KEY=secret")
	prompt(t, l)
	l.Submit("code")
	if r := wait(t, l); r != (LoginResult{State: LoginFailed, Reason: LoginNotSignedInAfter}) {
		t.Errorf("result %+v", r)
	}
}

func TestLoginCancelKillsTheGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child")
	name, home := fakeLoginAgent(t, pasteFlow, `sleep 30 & echo $! > `+pidFile+`; echo "visit: https://claude.com/a"; wait`)
	l := start(t, name, home)
	prompt(t, l)
	l.Cancel()
	if r := wait(t, l); r.State != LoginCancelled {
		t.Errorf("result %+v", r)
	}
	b, _ := os.ReadFile(pidFile)
	pid := strings.TrimSpace(string(b))
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat("/proc/" + pid); err != nil || pid == "" {
			break
		}
		if s, _ := os.ReadFile("/proc/" + pid + "/stat"); strings.Contains(string(s), ") Z ") {
			break // a zombie awaiting its reaper is dead
		}
		if time.Now().After(deadline) {
			t.Fatalf("child %s still running after Cancel", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestLoginExpires(t *testing.T) {
	flow := pasteFlow
	flow.Expires = 300 * time.Millisecond
	name, home := fakeLoginAgent(t, flow, `echo "visit: https://claude.com/a"; sleep 30`)
	l := start(t, name, home)
	if p := prompt(t, l); p.ExpiresAt.IsZero() {
		t.Error("no expiry in prompt")
	}
	if r := wait(t, l); r.State != LoginExpired {
		t.Errorf("result %+v", r)
	}
}

// The context only bounds starting: a sign-in outlives the request that
// started it.
func TestLoginOutlivesStartContext(t *testing.T) {
	name, home := fakeLoginAgent(t, pasteFlow, pasteScript)
	ctx, cancel := context.WithCancel(context.Background())
	l, err := StartLogin(ctx, name, LoginOptions{Env: []string{"HOME=" + home}})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Cancel()
	cancel()
	prompt(t, l)
	if err := l.Submit("good-code#state"); err != nil {
		t.Fatal(err)
	}
	if r := wait(t, l); r.State != LoginSucceeded {
		t.Errorf("result %+v", r)
	}
}

func TestLoginEndsWithoutLink(t *testing.T) {
	name, home := fakeLoginAgent(t, pasteFlow, `echo "something else"; exit 1`)
	l := start(t, name, home)
	if _, err := l.Prompt(context.Background()); !errors.Is(err, ErrLoginEnded) {
		t.Errorf("prompt: %v", err)
	}
	if r := wait(t, l); r.Reason != LoginLinkNotFound {
		t.Errorf("result %+v", r)
	}
	name, home = fakeLoginAgent(t, pasteFlow, `echo "getaddrinfo ENOTFOUND claude.com"; exit 1`)
	if r := wait(t, start(t, name, home)); r.Reason != LoginNetwork {
		t.Errorf("network: %+v", r)
	}
}

func TestLoginNotInstalled(t *testing.T) {
	name, home := fakeLoginAgent(t, pasteFlow, "")
	h := All[name]
	f := *h.Auth.Methods[1].Flow
	f.Cmd = []string{"/nonexistent/agent-binary", "login"}
	h.Auth.Methods[1].Flow = &f
	All[name] = h
	l := start(t, name, home)
	if _, err := l.Prompt(context.Background()); !errors.Is(err, ErrLoginEnded) {
		t.Errorf("prompt: %v", err)
	}
	if r := wait(t, l); r != (LoginResult{State: LoginFailed, Reason: LoginNotInstalled}) {
		t.Errorf("result %+v", r)
	}
}

func TestLoginOffersAndHosts(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		offers := LoginOffers(agent, "")
		if len(offers) != 1 || offers[0].Method != AuthSubscriptionOAuth || len(offers[0].Hosts) == 0 {
			t.Errorf("%s offers %+v", agent, offers)
		}
		if offers[0].Proven {
			t.Errorf("%s: offered as proven, but no real sign-in has completed", agent)
		}
		if f := All[agent].Auth.Methods[0].Flow; f == nil || len(f.Cmd) == 0 {
			t.Errorf("%s: flow has no command", agent)
		}
	}
	if err := CheckLoginURL("claude", "https://claude.com/cai/oauth/authorize?x=1"); err != nil {
		t.Error(err)
	}
	if err := CheckLoginURL("codex", "https://auth.openai.com/codex/device"); err != nil {
		t.Error(err)
	}
	if err := CheckLoginURL("codex", "https://claude.com/x"); err == nil {
		t.Error("codex accepted a claude link")
	}
	if err := CheckLoginURL("gemini", "https://accounts.google.com/x"); err == nil {
		t.Error("an agent with no flow accepted a link")
	}
}

func TestLoginTypesJSON(t *testing.T) {
	b, _ := json.Marshal(LoginPrompt{URL: "https://claude.com/a", NeedsCode: true})
	if string(b) != `{"url":"https://claude.com/a","needs_code":true}` {
		t.Errorf("prompt json %s", b)
	}
	b, _ = json.Marshal(LoginResult{State: LoginFailed, Reason: LoginCodeRejected})
	if string(b) != `{"state":"failed","reason":"code_rejected"}` {
		t.Errorf("result json %s", b)
	}
	b, _ = json.Marshal(LoginChoice{ID: "chatgpt", Label: "ChatGPT", Cmd: []string{"x"}})
	if string(b) != `{"id":"chatgpt","label":"ChatGPT"}` {
		t.Errorf("choice json %s", b)
	}
}

func TestLoginRequiredError(t *testing.T) {
	var err error = &LoginRequiredError{Agent: "claude", EnvVar: "CLAUDE_CODE_OAUTH_TOKEN"}
	if !errors.Is(err, ErrLoginRequired) {
		t.Error("not ErrLoginRequired")
	}
	var lre *LoginRequiredError
	if !errors.As(err, &lre) || lre.EnvVar != "CLAUDE_CODE_OAUTH_TOKEN" {
		t.Error("errors.As")
	}
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	if v := CredentialEnvInUse("claude", nil); v != "" {
		t.Errorf("no env: %q", v)
	}
	if v := CredentialEnvInUse("claude", []string{"CLAUDE_CODE_OAUTH_TOKEN=x"}); v != "CLAUDE_CODE_OAUTH_TOKEN" {
		t.Errorf("token: %q", v)
	}
	if v := CredentialEnvInUse("claude", []string{"CLAUDE_CODE_OAUTH_TOKEN=x", "ANTHROPIC_API_KEY=y"}); v != "ANTHROPIC_API_KEY" {
		t.Errorf("key wins: %q", v)
	}
}

func TestStripTerminal(t *testing.T) {
	in := "visit: \x1b]8;;https://a\x07https://claude.com/x\x1b]8;;\x07\r\n\x1b[1mbold\x1b[0m"
	if got := stripTerminal(in); got != "visit: https://claude.com/x\nbold" {
		t.Errorf("%q", got)
	}
}
