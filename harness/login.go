package harness

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

// StartLogin runs an agent's own sign-in command on a machine with no
// browser and relays what the person must do somewhere else: open a link,
// enter or read back a code. It only ever drives the agent's CLI (claude
// auth login, codex login --device-auth); the agent stores the login where
// it always does, for the same user that later runs it.
//
// Nothing the sign-in prints is logged, returned in an error or put in a
// Reason: the link and codes are returned once, in LoginPrompt, and the
// rest of the output is dropped.

// LoginFlow is how StartLogin runs one AuthMethod, measured per agent.
type LoginFlow struct {
	// Cmd runs the sign-in; Env is added to its environment.
	Cmd []string
	Env []string

	// URLPattern finds the link in the output: a regexp whose first group
	// is the link. AllowedHosts are the hosts the link may point at; it
	// must also be https. A link that fails either ends the login with
	// link_not_allowed.
	URLPattern   string
	AllowedHosts []string

	// CodePattern finds a code the person types on the vendor's page (a
	// device code): a regexp whose first group is the code. Empty when the
	// flow shows none.
	CodePattern string

	// PasteCode: the agent waits on stdin for a code the vendor's page
	// shows the person, which they paste back (Login.Submit).
	PasteCode bool

	// Expires is how long the link and code stay valid, when the agent
	// says. The login process is ended then; 0 uses LoginDefaultLimit.
	Expires time.Duration

	// Failures map output to a reason when the process fails.
	Failures []LoginFailure

	// Choices are the providers the person picks between first, for agents
	// that sign in to another vendor's account (opencode, kilo, hermes,
	// omp). Empty for most.
	Choices []LoginChoice

	// ProvenOn records a sign-in completed end to end with a real account
	// through StartLogin: the agent version and the date. Empty means it
	// was only measured up to the prompt, and callers should not offer it.
	ProvenOn string
}

// LoginFailure maps a pattern in a failed sign-in's output to a reason.
type LoginFailure struct {
	Pattern string
	Reason  LoginReason
}

// LoginChoice is one provider a person can sign in with.
type LoginChoice struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	Subscription string `json:"subscription,omitempty"`
	// Cmd replaces LoginFlow.Cmd for this choice, when it differs.
	Cmd []string `json:"-"`
}

// LoginReason says why a sign-in did not succeed. It is a fixed code:
// callers word it for people, and no agent output ever reaches it.
type LoginReason string

const (
	LoginCodeRejected     LoginReason = "code_rejected"
	LoginExpiredReason    LoginReason = "expired"
	LoginNetwork          LoginReason = "network"
	LoginNotInstalled     LoginReason = "not_installed"
	LoginLinkNotFound     LoginReason = "link_not_found"
	LoginLinkNotAllowed   LoginReason = "link_not_allowed"
	LoginNotSignedInAfter LoginReason = "not_signed_in_after"
	LoginNoFlow           LoginReason = "no_flow"
	LoginUnknownReason    LoginReason = "unknown"
)

// LoginState is where a sign-in is.
type LoginStateValue string

const (
	LoginWaiting   LoginStateValue = "waiting"
	LoginSucceeded LoginStateValue = "succeeded"
	LoginFailed    LoginStateValue = "failed"
	LoginExpired   LoginStateValue = "expired"
	LoginCancelled LoginStateValue = "cancelled"
)

// LoginOffer is a sign-in StartLogin can run for an agent.
type LoginOffer struct {
	Agent        string        `json:"agent"`
	Method       AuthKind      `json:"method"`
	Subscription string        `json:"subscription,omitempty"`
	Choices      []LoginChoice `json:"choices,omitempty"`
	// Hosts are the hosts the link may point at (LoginFlow.AllowedHosts).
	Hosts []string `json:"hosts"`
	// Proven: a sign-in has completed end to end with a real account.
	Proven bool `json:"proven"`
}

// LoginPrompt is what the person needs to finish signing in.
type LoginPrompt struct {
	URL string `json:"url"`
	// Code is shown to the person to enter on the vendor's page; empty
	// when the flow has none.
	Code string `json:"code,omitempty"`
	// NeedsCode: the vendor's page will show a code to paste back, which
	// goes to Login.Submit.
	NeedsCode bool      `json:"needs_code"`
	ExpiresAt time.Time `json:"expires_at,omitzero"`
}

// LoginResult is how a sign-in ended.
type LoginResult struct {
	State  LoginStateValue `json:"state"`
	Reason LoginReason     `json:"reason,omitempty"`
}

// LoginOptions are StartLogin's inputs.
type LoginOptions struct {
	// Method picks the AuthMethod by kind; empty takes the agent's first
	// method with a Flow.
	Method AuthKind
	// Choice is a LoginChoice.ID, required when the flow has Choices.
	Choice string
	// Env is added to os.Environ: the same user and environment the agent
	// will later run with (HOME, the account dir env var).
	Env []string
}

// LoginDefaultLimit ends a sign-in whose flow does not say when its link
// expires.
var LoginDefaultLimit = 15 * time.Minute

// LoginOffers lists the sign-ins StartLogin can run for the agent at the
// installed version (empty if unknown).
func LoginOffers(name, version string) []LoginOffer {
	h, ok := All[name]
	if !ok {
		return nil
	}
	var out []LoginOffer
	for _, m := range h.Auth.Methods {
		if m.Flow == nil {
			continue
		}
		out = append(out, LoginOffer{
			Agent: name, Method: m.Kind, Subscription: m.Subscription,
			Choices: m.Flow.Choices, Hosts: m.Flow.AllowedHosts, Proven: m.Flow.ProvenOn != "",
		})
	}
	return out
}

// LoginHosts returns every host a sign-in link of the agent may point at.
func LoginHosts(name string) []string {
	var hosts []string
	for _, m := range All[name].Auth.Methods {
		if m.Flow != nil {
			hosts = append(hosts, m.Flow.AllowedHosts...)
		}
	}
	return hosts
}

// ErrLinkNotAllowed is CheckLoginURL's error.
var ErrLinkNotAllowed = errors.New("harness: sign-in link is not an https link to the agent's sign-in host")

// CheckLoginURL reports whether link is one the agent's sign-in may show:
// https, no credentials in it, and a host in LoginHosts.
func CheckLoginURL(name, link string) error {
	return checkLinkHosts(link, LoginHosts(name))
}

func checkLinkHosts(link string, hosts []string) error {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return ErrLinkNotAllowed
	}
	host := strings.ToLower(u.Hostname())
	for _, h := range hosts {
		if host == strings.ToLower(h) {
			return nil
		}
	}
	return ErrLinkNotAllowed
}

// Login is one running sign-in. It ends on success, failure, Cancel, or
// when its link expires; the context given to StartLogin only bounds
// starting it.
type Login struct {
	agent string
	flow  LoginFlow
	env   []string
	cmd   *exec.Cmd
	stdin io.WriteCloser

	ready chan struct{} // closed once the prompt is known
	done  chan struct{} // closed once the result is known

	mu        sync.Mutex
	prompt    LoginPrompt
	result    LoginResult
	submitted bool
	ending    LoginStateValue // set by Cancel or the expiry timer before the kill
	readyOnce sync.Once
}

// maxLoginOutput bounds how much sign-in output is kept for matching.
const maxLoginOutput = 64 << 10

// StartLogin starts the agent's sign-in. Call Prompt for what to show, then
// Wait for the outcome.
func StartLogin(ctx context.Context, name string, o LoginOptions) (*Login, error) {
	h, ok := All[name]
	if !ok {
		return nil, fmt.Errorf("harness: %s is not an agent inference knows", name)
	}
	var flow *LoginFlow
	for _, m := range h.Auth.Methods {
		if m.Flow != nil && (o.Method == "" || m.Kind == o.Method) {
			flow = m.Flow
			break
		}
	}
	if flow == nil {
		return nil, fmt.Errorf("harness: %s has no sign-in StartLogin can run (%s)", name, LoginNoFlow)
	}
	f := *flow
	if len(f.Choices) > 0 {
		var choice *LoginChoice
		for i := range f.Choices {
			if f.Choices[i].ID == o.Choice {
				choice = &f.Choices[i]
			}
		}
		if choice == nil {
			return nil, fmt.Errorf("harness: %s sign-in needs a choice of provider", name)
		}
		if len(choice.Cmd) > 0 {
			f.Cmd = choice.Cmd
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	l := &Login{agent: name, flow: f, ready: make(chan struct{}), done: make(chan struct{})}
	// The login process gets the agent user's environment without the
	// agent's own credential variables: it is saving a login, and a set
	// token must not stand in for one.
	l.env = append(withoutVars(os.Environ(), credentialVars(h)), o.Env...)
	l.env = withoutVars(l.env, credentialVars(h))
	l.env = append(l.env, "NO_COLOR=1", "TERM=dumb")
	l.env = append(l.env, f.Env...)

	l.cmd = exec.Command(f.Cmd[0], f.Cmd[1:]...)
	l.cmd.Env = l.env
	if home := lookupEnv(l.env, "HOME"); home != "" {
		l.cmd.Dir = home
	}
	newProcessGroup(l.cmd)
	stdin, err := l.cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	l.stdin = stdin
	pr, pw := io.Pipe()
	l.cmd.Stdout, l.cmd.Stderr = pw, pw
	if err := l.cmd.Start(); err != nil {
		pw.Close()
		l.finish(LoginResult{State: LoginFailed, Reason: LoginNotInstalled})
		return l, nil
	}

	limit := f.Expires
	if limit <= 0 {
		limit = LoginDefaultLimit
	}
	timer := time.AfterFunc(limit, func() { l.end(LoginExpired) })

	out := make(chan string, 1)
	go func() { out <- l.read(pr) }()
	go func() {
		err := l.cmd.Wait()
		pw.Close()
		timer.Stop()
		l.finish(l.conclude(err, <-out))
	}()
	return l, nil
}

// read scans the output for the prompt as it arrives and returns all of it
// (bounded) for the failure patterns.
func (l *Login) read(r io.Reader) string {
	urlRe := regexp.MustCompile(l.flow.URLPattern)
	var codeRe *regexp.Regexp
	if l.flow.CodePattern != "" {
		codeRe = regexp.MustCompile(l.flow.CodePattern)
	}
	var buf []byte
	chunk := make([]byte, 4096)
	for {
		n, err := r.Read(chunk)
		if n > 0 && len(buf) < maxLoginOutput {
			buf = append(buf, chunk[:n]...)
			l.scan(stripTerminal(string(buf)), urlRe, codeRe)
		}
		if err != nil {
			io.Copy(io.Discard, r)
			return stripTerminal(string(buf))
		}
	}
}

func (l *Login) scan(text string, urlRe, codeRe *regexp.Regexp) {
	select {
	case <-l.ready:
		return
	default:
	}
	m := urlRe.FindStringSubmatch(text)
	if len(m) < 2 {
		return
	}
	code := ""
	if codeRe != nil {
		c := codeRe.FindStringSubmatch(text)
		if len(c) < 2 {
			return // the code comes after the link; wait for it
		}
		code = c[1]
	}
	if checkLinkHosts(m[1], l.flow.AllowedHosts) != nil {
		l.mu.Lock()
		if l.ending == "" {
			l.ending = LoginFailed
		}
		l.result = LoginResult{State: LoginFailed, Reason: LoginLinkNotAllowed}
		l.mu.Unlock()
		killGroup(l.cmd)
		return
	}
	l.mu.Lock()
	l.prompt = LoginPrompt{URL: m[1], Code: code, NeedsCode: l.flow.PasteCode}
	if l.flow.Expires > 0 {
		l.prompt.ExpiresAt = time.Now().Add(l.flow.Expires)
	}
	l.mu.Unlock()
	l.readyOnce.Do(func() { close(l.ready) })
}

// conclude decides the result once the process has exited.
func (l *Login) conclude(waitErr error, output string) LoginResult {
	l.mu.Lock()
	ending, preset := l.ending, l.result
	l.mu.Unlock()
	switch ending {
	case LoginCancelled, LoginExpired:
		return LoginResult{State: ending}
	case LoginFailed:
		return preset
	}
	shown := false
	select {
	case <-l.ready:
		shown = true
	default:
	}
	if waitErr == nil {
		if !shown {
			return LoginResult{State: LoginFailed, Reason: LoginLinkNotFound}
		}
		return l.verify()
	}
	for _, f := range l.flow.Failures {
		if regexp.MustCompile(f.Pattern).MatchString(output) {
			return LoginResult{State: LoginFailed, Reason: f.Reason}
		}
	}
	if networkRe.MatchString(output) {
		return LoginResult{State: LoginFailed, Reason: LoginNetwork}
	}
	if shown {
		return LoginResult{State: LoginFailed, Reason: LoginUnknownReason}
	}
	return LoginResult{State: LoginFailed, Reason: LoginLinkNotFound}
}

var networkRe = regexp.MustCompile(`(?i)ENOTFOUND|ECONNREFUSED|ECONNRESET|ETIMEDOUT|EAI_AGAIN|getaddrinfo|network (is )?unreachable|could not resolve|connection refused|dns error|error sending request`)

// verify checks, after the sign-in exited 0, that the agent now has a saved
// login: the status check runs with the agent's credential variables
// removed, so a token in the environment cannot pass for one.
func (l *Login) verify() LoginResult {
	h := All[l.agent]
	if h.Auth.Status != nil {
		ctx, cancel := context.WithTimeout(context.Background(), StatusTimeout)
		defer cancel()
		s := *h.Auth.Status
		if len(s.Providers) == 0 {
			r, err := s.runIn(ctx, s.Cmd, l.env)
			if err == nil && r.State == LoginLoggedIn {
				return LoginResult{State: LoginSucceeded}
			}
			return LoginResult{State: LoginFailed, Reason: LoginNotSignedInAfter}
		}
	}
	if ok, _ := CredentialsPresent(l.agent, l.env...); ok {
		return LoginResult{State: LoginSucceeded}
	}
	return LoginResult{State: LoginFailed, Reason: LoginNotSignedInAfter}
}

func (l *Login) finish(r LoginResult) {
	l.mu.Lock()
	l.result = r
	l.mu.Unlock()
	l.readyOnce.Do(func() { close(l.ready) })
	select {
	case <-l.done:
	default:
		close(l.done)
	}
}

// end stops the process with the given outcome.
func (l *Login) end(state LoginStateValue) {
	l.mu.Lock()
	if l.ending != "" {
		l.mu.Unlock()
		return
	}
	l.ending = state
	l.mu.Unlock()
	if l.cmd != nil {
		killGroup(l.cmd)
	}
}

// ErrLoginEnded is Prompt's error when the sign-in ended before showing a
// link; Wait has the reason.
var ErrLoginEnded = errors.New("harness: the sign-in ended before it showed a link")

// Prompt waits until the sign-in shows its link (and code), and returns
// them. If the sign-in ends first it returns ErrLoginEnded, and Wait says
// why.
func (l *Login) Prompt(ctx context.Context) (LoginPrompt, error) {
	select {
	case <-l.ready:
	case <-ctx.Done():
		return LoginPrompt{}, ctx.Err()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.prompt.URL == "" {
		return LoginPrompt{}, ErrLoginEnded
	}
	return l.prompt, nil
}

// Submit errors.
var (
	ErrNoCodeExpected = errors.New("harness: this sign-in does not take a code")
	ErrCodeInvalid    = errors.New("harness: the code is empty or has characters a code does not have")
	ErrCodeSubmitted  = errors.New("harness: a code was already submitted for this sign-in")
	ErrLoginNotActive = errors.New("harness: the sign-in is no longer waiting")
)

// Submit passes the code the person pasted to the agent, on its stdin. It
// is accepted once: a rejected code ends the sign-in, and a new one starts
// with a new link.
func (l *Login) Submit(code string) error {
	if !l.flow.PasteCode {
		return ErrNoCodeExpected
	}
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 4096 || strings.IndexFunc(code, unicode.IsControl) >= 0 {
		return ErrCodeInvalid
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-l.done:
		return ErrLoginNotActive
	default:
	}
	if l.prompt.URL == "" {
		return ErrLoginNotActive
	}
	if l.submitted {
		return ErrCodeSubmitted
	}
	l.submitted = true
	if _, err := io.WriteString(l.stdin, code+"\n"); err != nil {
		return ErrLoginNotActive
	}
	return nil
}

// Wait blocks until the sign-in ends, or ctx does (then it reports waiting).
func (l *Login) Wait(ctx context.Context) LoginResult {
	select {
	case <-l.done:
	case <-ctx.Done():
		return LoginResult{State: LoginWaiting}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.result
}

// Cancel ends the sign-in and everything it started.
func (l *Login) Cancel() error {
	l.end(LoginCancelled)
	return nil
}

// credentialVars are the env vars that sign the agent in on their own, or
// carry a credential, which a sign-in must not see.
func credentialVars(h Harness) []string {
	var vars []string
	for _, m := range h.Auth.Methods {
		if m.Kind == AuthCloudSSO || m.Kind == AuthProviderConfig {
			continue
		}
		vars = append(vars, m.KeyEnv...)
		vars = append(vars, m.EnvVars...)
	}
	return vars
}

func withoutVars(env, names []string) []string {
	out := env[:0:0]
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if !contains(names, k) {
			out = append(out, kv)
		}
	}
	return out
}

// terminalRe matches terminal escape sequences: CSI (colors, cursor) and
// OSC (hyperlinks, titles).
var terminalRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]`)

func stripTerminal(s string) string {
	return strings.ReplaceAll(terminalRe.ReplaceAllString(s, ""), "\r", "")
}
