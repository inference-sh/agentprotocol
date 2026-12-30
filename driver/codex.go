package driver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/inference-sh/agentprotocol/harness"
	ap "github.com/inference-sh/agentprotocol/model"
	"github.com/inference-sh/agentprotocol/protocol/codexapp"
	subagentcodex "github.com/inference-sh/agentprotocol/report/subagent/codex"
	codexusage "github.com/inference-sh/agentprotocol/report/usage/codex"
)

// KindCodex names the native Codex backend.
const KindCodex = string(harness.DriverCodex)

// CodexBackend runs Codex through `codex app-server`, the JSON-RPC server in
// the codex CLI that OpenAI's IDE extension uses. No adapter sits in between.
//
// Codex runs as the user: it reads its own login from CODEX_HOME, which is
// where an account profile is selected through Env. Nothing here reads or
// passes a credential.
type CodexBackend struct {
	// Command is the codex binary. Empty means "codex" on PATH.
	Command string

	// Args follow "app-server", for config overrides such as
	// "-c", `model_provider="..."`.
	Args []string

	// Env is the child environment. Nil inherits the parent's. Set
	// CODEX_HOME here to select an account profile.
	Env []string

	// Version is the installed codex version (codex --version), when the
	// caller knows it; ForHarnessVersion sets it. Features the registry
	// records for codex with a version range (harness.Harness.Features) are
	// then used only on versions that have them. Empty assumes every feature.
	Version string

	// ClientName and ClientVersion identify us during initialize. Codex puts
	// them in its user agent.
	ClientName    string
	ClientVersion string

	// SubagentOutput sends what a spawned agent says and does (its text and
	// tool calls) as content and tool events with SubagentID set. Without
	// it they are dropped and only the subagent.* events report it.
	SubagentOutput bool

	// ApprovalPolicy is sent on thread start and resume. Empty means
	// "untrusted": codex asks before anything outside its known-safe set.
	//
	// It is always sent, so a user config that says "never" does not silently
	// turn approvals off for a session driven from here. Setting "never" is
	// possible, and is the caller's decision, never this package's default.
	// SessionConfig.Approvals set to ApprovalsSkip overrides it with "never"
	// for that session.
	ApprovalPolicy string

	// Sandbox is the sandbox mode: "read-only", "workspace-write" or
	// "danger-full-access". Empty leaves it to the user's codex config.
	Sandbox string

	// ApprovalsReviewer routes approval requests. Empty means "user": every
	// request reaches the caller as an approval-required event rather than
	// being decided by codex's automatic reviewer.
	ApprovalsReviewer string

	// Config is codex configuration for this session's thread, sent as the
	// config of thread/start and thread/resume. Keys are dotted config paths
	// as in `-c key=value` ("model_reasoning_effort",
	// "features.some_flag"); values are anything that encodes to JSON.
	//
	// Unlike Args, which configure the whole app-server process, this is
	// scoped to the thread, and it reaches settings codex accepts only per
	// thread. bypass_hook_trust is one: codex 0.156.1 honours it here and
	// ignores it as `-c` on app-server. It runs hooks nobody reviewed, so it
	// is the caller's decision and never set by this package. Nil sends none.
	Config map[string]any

	// Stderr receives codex's stderr (its own logs) as it is written. Nil
	// keeps only a short tail. The tail is kept either way and quoted in the
	// error when Open fails and when codex exits on its own.
	Stderr io.Writer

	// OnDiagnostic receives protocol-level observations that are not events:
	// warnings codex reports, retries, server requests this client declines,
	// and notifications for other threads. Nil discards them.
	OnDiagnostic func(string)
}

// Kind implements Backend.
func (b *CodexBackend) Kind() string { return KindCodex }

// Capabilities implements Backend.
//
// Steer: a prompt during a running turn is sent as turn/steer against the
// active turn, which codex accepts and feeds into that turn's next model
// request. Measured on codex-cli 0.137.0 and 0.156.1.
//
// Resume: thread/resume by thread id in a fresh process restores the
// conversation; the next model request carries the earlier turns.
//
// Tools: SessionConfig.Tools are codex dynamic tools, declared on
// thread/start (experimental API) with no namespace, so the model sees the
// bare name. Codex calls one with an item/tool/call request, answered from
// CallTool with no approval; tool.started and tool.completed come once each
// from its dynamicToolCall item, ToolInvocationID the model's call id. A
// thread keeps its tools: on resume codex offers the ones it started with
// (thread/resume takes none), and CallTool runs them. Measured on codex-cli
// 0.137.0, 0.148.0 and 0.156.1.
//
// OnlyCallerTools: launch overrides (codexOwnToolsOff), no environment on
// the thread and on every turn, and every MCP server in the user's config
// disabled for the thread. The model is then offered the caller's tools and
// nothing else on 0.148.0, 0.156.1 and 0.167.0. Before 0.146.0 codex always offers
// update_plan, so it is false for an older Version, and Open checks the
// version codex reports either way.
func (b *CodexBackend) Capabilities() Capabilities {
	return Capabilities{
		Steer:           b.has(harness.FeatureTurnSteer),
		Approvals:       true,
		Interrupt:       true,
		Resume:          true,
		Tools:           true,
		OnlyCallerTools: b.has(harness.FeatureOnlyCallerTools),
		Images:          true,
	}
}

// codexOwnToolsOff are the `-c` overrides that turn codex's own tools off
// for SessionConfig.OnlyCallerTools, with a thread started with no
// environment (no shell, apply_patch or view_image). They go on the
// app-server command line: codex 0.156.1 ignores orchestrator.skills.enabled
// in thread/start's config, and codex 0.167.0 offers view_image with no
// environment unless features.view_image is off. Keys a version does not
// know are ignored by it.
var codexOwnToolsOff = []string{
	"features.shell_tool=false",
	"features.view_image=false",
	"features.goals=false",
	"features.multi_agent=false",
	"features.image_generation=false",
	"features.tool_suggest=false",
	"features.apps=false",
	"features.plugins=false",
	`web_search="disabled"`,
	"tools.experimental_request_user_input.enabled=false",
	"tools.update_plan.enabled=false",
	"orchestrator.skills.enabled=false",
	"orchestrator.mcp.enabled=false",
}

// has reports whether the installed codex has a version-ranged feature,
// true when the version is not known.
func (b *CodexBackend) has(feature string) bool {
	return b.Version == "" || harness.All["codex"].HasFeature(feature, b.Version)
}

func (b *CodexBackend) diagnose(msg string) {
	if b.OnDiagnostic != nil {
		b.OnDiagnostic(msg)
	}
}

// Open implements Backend.
func (b *CodexBackend) Open(ctx context.Context, cfg SessionConfig) (Session, error) {
	if err := checkCallerTools(cfg, b.Capabilities()); err != nil {
		return nil, err
	}
	dynamicTools, err := codexDynamicTools(cfg.Tools)
	if err != nil {
		return nil, err
	}
	args := b.Args
	if cfg.OnlyCallerTools {
		args = append([]string(nil), b.Args...)
		for _, kv := range codexOwnToolsOff {
			args = append(args, "-c", kv)
		}
	}
	threadConfig, err := encodeConfig(b.Config)
	if err != nil {
		return nil, err
	}

	s := &codexSession{
		backend:         b,
		runID:           cfg.RunID,
		chatID:          cfg.ChatID,
		pump:            newEventPump(),
		pending:         map[string]*codexApproval{},
		byRPC:           map[string]string{},
		openTools:       map[string]string{},
		callTool:        cfg.CallTool,
		onlyCallerTools: cfg.OnlyCallerTools,
		calls:           map[string]*codexToolCall{},
		prompts:         make(chan Input, 64),
		stop:            make(chan struct{}),
		watched:         make(chan struct{}),
	}

	name := b.ClientName
	if name == "" {
		name = "agentprotocol"
	}
	version := b.ClientVersion
	if version == "" {
		version = "0"
	}

	var stderr io.Writer
	stderr, s.stderr = agentStderr(b.Stderr)
	var caps *codexapp.InitializeCapabilities
	if len(dynamicTools) > 0 || cfg.OnlyCallerTools {
		// dynamicTools and environments are experimental fields of
		// thread/start.
		experimental := true
		caps = &codexapp.InitializeCapabilities{ExperimentalApi: &experimental}
	}
	proc, err := codexapp.Spawn(ctx, codexapp.ProcessConfig{
		Command:      b.Command,
		Args:         args,
		Dir:          cfg.WorkDir,
		Env:          b.Env,
		Stderr:       stderr,
		Capabilities: caps,
	}, codexapp.ClientInfo{Name: name, Version: version}, codexapp.Handler{
		OnNotification: s.onNotification,
		OnRequest:      s.onRequest,
	})
	if err != nil {
		return nil, s.stderr.quoteErr(err)
	}
	s.proc = proc
	s.stderr.flushWith(proc.FlushStderr)

	if cfg.OnlyCallerTools {
		// The version that answered, which Version (when set at all) only
		// claims: an older codex would keep a tool of its own.
		running := codexUserAgentVersion(proc.Init.UserAgent)
		if !harness.All["codex"].HasFeature(harness.FeatureOnlyCallerTools, running) {
			_ = proc.Kill()
			return nil, fmt.Errorf("driver: OnlyCallerTools needs codex %s or later, which can turn all its own tools off; this is %q",
				harness.All["codex"].Features[harness.FeatureOnlyCallerTools].From, proc.Init.UserAgent)
		}
		off, err := codexMCPServersOff(ctx, proc, cfg.WorkDir)
		if err != nil {
			_ = proc.Kill()
			return nil, s.stderr.quoteErr(err)
		}
		if threadConfig == nil {
			threadConfig = map[string]json.RawMessage{}
		}
		for k, v := range off {
			threadConfig[k] = v
		}
	}

	policy := codexapp.AskForApprovalUntrusted
	if b.ApprovalPolicy != "" {
		policy = codexapp.AskForApproval(mustJSON(b.ApprovalPolicy))
	}
	if cfg.Approvals == ApprovalsSkip {
		policy = codexapp.AskForApprovalNever
	}
	reviewer := codexapp.ApprovalsReviewerUser
	if b.ApprovalsReviewer != "" {
		reviewer = codexapp.ApprovalsReviewer(b.ApprovalsReviewer)
	}
	var sandbox *codexapp.SandboxMode
	if b.Sandbox != "" {
		m := codexapp.SandboxMode(b.Sandbox)
		sandbox = &m
	}

	var thread codexapp.Thread
	if cfg.ResumeSessionID != "" {
		res, err := proc.ThreadResume(ctx, codexapp.ThreadResumeParams{
			ThreadID:              cfg.ResumeSessionID,
			Cwd:                   optional(cfg.WorkDir),
			Model:                 optional(cfg.Model),
			DeveloperInstructions: optional(cfg.Instructions),
			ApprovalPolicy:        policy,
			ApprovalsReviewer:     &reviewer,
			Sandbox:               sandbox,
			Config:                threadConfig,
		})
		if err != nil {
			_ = proc.Kill()
			return nil, s.stderr.quoteErr(fmt.Errorf("driver: resume codex thread %s: %w", cfg.ResumeSessionID, err))
		}
		thread, s.model = res.Thread, res.Model
		b.diagnose(fmt.Sprintf("resumed codex thread %s with %d turn(s) of history", thread.ID, len(thread.Turns)))
	} else {
		start := codexThreadStart{ThreadStartParams: codexapp.ThreadStartParams{
			Cwd:                   optional(cfg.WorkDir),
			Model:                 optional(cfg.Model),
			DeveloperInstructions: optional(cfg.Instructions),
			ApprovalPolicy:        policy,
			ApprovalsReviewer:     &reviewer,
			Sandbox:               sandbox,
			Config:                threadConfig,
			DynamicTools:          dynamicTools,
		}}
		if cfg.OnlyCallerTools {
			start.Environments = &[]json.RawMessage{}
		}
		var res codexapp.ThreadStartResponse
		if err := proc.Call(ctx, codexapp.MethodThreadStart, start, &res); err != nil {
			_ = proc.Kill()
			return nil, s.stderr.quoteErr(fmt.Errorf("driver: start codex thread: %w", err))
		}
		thread, s.model = res.Thread, res.Model
		s.usage.Fresh()
	}

	s.mu.Lock()
	s.id = thread.ID
	s.mu.Unlock()

	go s.pump.run()
	s.emit(ap.NewEvent(ap.AgentEventRunStarted, s.runID, s.chatID, ap.RunStartedPayload{}))
	go s.readAccount()
	go s.sendLoop()
	go s.watch()
	return s, nil
}

// codexMCPServersOff is the thread config that disables every MCP server
// the user's codex config (as seen from workDir) declares, whose tools would
// otherwise reach the model beside the caller's.
func codexMCPServersOff(ctx context.Context, proc *codexapp.Process, workDir string) (map[string]json.RawMessage, error) {
	var res struct {
		Config struct {
			MCPServers map[string]json.RawMessage `json:"mcp_servers"`
		} `json:"config"`
	}
	params := map[string]any{}
	if workDir != "" {
		params["cwd"] = workDir
	}
	if err := proc.Call(ctx, codexapp.MethodConfigRead, params, &res); err != nil {
		return nil, fmt.Errorf("driver: read codex config for OnlyCallerTools: %w", err)
	}
	off := map[string]json.RawMessage{}
	for name := range res.Config.MCPServers {
		if strings.ContainsAny(name, ".\"' ") {
			return nil, fmt.Errorf("driver: OnlyCallerTools cannot turn off codex MCP server %q: the name does not fit a config path", name)
		}
		off["mcp_servers."+name+".enabled"] = json.RawMessage("false")
	}
	return off, nil
}

// codexUserAgentVersion reads the codex version from initialize's user
// agent, "<client>/<codex version> (<os>) ...".
func codexUserAgentVersion(ua string) string {
	_, rest, ok := strings.Cut(ua, "/")
	if !ok {
		return ""
	}
	v, _, _ := strings.Cut(rest, " ")
	return harness.ParseVersion(v)
}

// codexThreadStart and codexTurnStart are thread/start and turn/start with
// the experimental environments field. An empty list runs with no
// environment, which has no shell, apply_patch or view_image
// (OnlyCallerTools). The thread's list covers a new thread; thread/resume
// has no such field and restores the environment, so every turn/start sends
// it too. The generated params cannot send it, since omitempty drops an
// empty slice.
type codexThreadStart struct {
	codexapp.ThreadStartParams
	Environments *[]json.RawMessage `json:"environments,omitempty"`
}

type codexTurnStart struct {
	codexapp.TurnStartParams
	Environments *[]json.RawMessage `json:"environments,omitempty"`
}

// codexDynamicTools declares SessionConfig.Tools as codex dynamic tools,
// with no namespace, so the model, the events and CallTool all see the name
// the caller gave. Codex 0.148 and later take the tagged form
// ({"type":"function",...}); 0.137 takes the same object untagged and
// ignores the type.
func codexDynamicTools(tools []ap.Tool) ([]codexapp.DynamicToolSpec, error) {
	list, err := callerTools(tools)
	if err != nil {
		return nil, err
	}
	var out []codexapp.DynamicToolSpec
	for _, t := range list {
		spec, err := codexapp.NewDynamicToolSpec(codexapp.FunctionDynamicToolSpec{
			Type:        codexapp.DynamicToolSpecTypeFunction,
			Name:        t.Name,
			Description: t.Description,
			InputSchema: t.InputSchema,
		})
		if err != nil {
			return nil, fmt.Errorf("driver: tool %q: %w", t.Name, err)
		}
		out = append(out, spec)
	}
	return out, nil
}

// encodeConfig turns CodexBackend.Config into the thread params' shape.
func encodeConfig(cfg map[string]any) (map[string]json.RawMessage, error) {
	if len(cfg) == 0 {
		return nil, nil
	}
	out := make(map[string]json.RawMessage, len(cfg))
	for k, v := range cfg {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("driver: codex config %q: %w", k, err)
		}
		out[k] = raw
	}
	return out, nil
}

// codexToolCall is a caller tool running for codex.
type codexToolCall struct {
	turnID string
	cancel context.CancelFunc
}

// codexApproval is one server request waiting on a human.
type codexApproval struct {
	method string
	rpcID  string
	turnID string
	tool   string
	params json.RawMessage
	answer chan any
	once   sync.Once
}

func (p *codexApproval) settle(v any) { p.once.Do(func() { p.answer <- v }) }

type codexSession struct {
	backend *CodexBackend
	proc    *codexapp.Process
	runID   string
	chatID  string
	model   string
	stderr  *tailBuffer

	prompts chan Input
	stop    chan struct{}
	watched chan struct{} // closed when watch has finished

	pump *eventPump

	closeOnce sync.Once
	closing   bool

	mu         sync.Mutex
	id         string
	activeTurn string
	turnIndex  int
	toolCount  int
	hasOutput  bool
	turnError  string
	turnAuth   bool // this turn failed for want of a login
	// lastCompleted is the id of the last turn codex reported completed.
	lastCompleted string
	pending       map[string]*codexApproval
	byRPC         map[string]string
	// openTools are tool items started and not yet completed, by item id.
	// Codex does not complete an item whose turn was interrupted, so these
	// are closed as cancelled when the turn ends.
	openTools map[string]string

	// callTool runs SessionConfig.Tools; calls are those running, by the
	// JSON-RPC id of codex's item/tool/call request.
	callTool ToolCaller
	calls    map[string]*codexToolCall
	// onlyCallerTools turns each turn's environment off.
	onlyCallerTools bool

	// usage turns the thread's running token totals into per-turn figures.
	usage codexusage.Turns
	// children are the threads this thread spawned, with the last status
	// reported for each; a final status is reported once.
	children map[string]ap.SubagentStatus
	// pushed are the rate-limit windows codex has pushed this session. The
	// limits read when the session opens can be answered after a push, and
	// a push is the newer figure.
	pushed map[string]bool
}

func (s *codexSession) ID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.id
}

func (s *codexSession) Events() <-chan ap.AgentEvent { return s.pump.out }

// Prompt queues input and returns. The send loop delivers prompts in order:
// as a new turn when none is running, or as a steer into the running one. The
// turn ends with turn.completed, or with an error event if codex refused the
// input or the turn failed.
func (s *codexSession) Prompt(ctx context.Context, in Input) error {
	select {
	case <-s.stop:
		return errors.New("driver: codex session is closed")
	default:
	}
	select {
	case s.prompts <- in:
		return nil
	case <-s.stop:
		return errors.New("driver: codex session is closed")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *codexSession) sendLoop() {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		select {
		case <-s.stop:
		case <-s.proc.Done():
		}
		cancel()
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case in := <-s.prompts:
			if err := s.send(ctx, in); err != nil && ctx.Err() == nil {
				s.emit(ap.NewEvent(ap.AgentEventError, s.runID, s.chatID, ap.ErrorPayload{Message: err.Error()}))
			}
		}
	}
}

func (s *codexSession) send(ctx context.Context, in Input) error {
	input := userInput(in)
	s.mu.Lock()
	thread, active := s.id, s.activeTurn
	s.mu.Unlock()

	if active != "" && !s.backend.has(harness.FeatureTurnSteer) {
		return fmt.Errorf("driver: codex %s has no turn/steer (added in %s); send the prompt after the turn ends",
			s.backend.Version, harness.All["codex"].Features[harness.FeatureTurnSteer].From)
	}
	if active != "" {
		_, err := s.proc.TurnSteer(ctx, codexapp.TurnSteerParams{ThreadID: thread, ExpectedTurnID: active, Input: input})
		if err == nil {
			return nil
		}
		var rpcErr *codexapp.Error
		if !errors.As(err, &rpcErr) {
			return fmt.Errorf("steer codex turn: %w", err)
		}
		// The turn ended between our look and codex's. Start a new one.
		s.backend.diagnose("turn/steer refused, starting a new turn instead: " + rpcErr.Error())
	}

	start := codexTurnStart{TurnStartParams: codexapp.TurnStartParams{ThreadID: thread, Input: input}}
	if s.onlyCallerTools {
		// A resumed thread gets its environment back; each turn turns it off.
		start.Environments = &[]json.RawMessage{}
	}
	var res codexapp.TurnStartResponse
	if err := s.proc.Call(ctx, codexapp.MethodTurnStart, start, &res); err != nil {
		return fmt.Errorf("start codex turn: %w", err)
	}
	s.mu.Lock()
	// turn/completed can be read before this reply is handled (a turn that
	// fails at once, such as a 401): do not bring a finished turn back.
	if s.activeTurn == "" && res.Turn.ID != s.lastCompleted {
		s.activeTurn = res.Turn.ID
	}
	s.mu.Unlock()
	return nil
}

// userInput converts our input to codex's. Images go as images, by URL or
// local path, which codex reads itself; any other attachment is named in the
// text, for codex to open with its own tools.
func userInput(in Input) []codexapp.UserInput {
	var out []codexapp.UserInput
	var named []ap.FileRef
	for _, f := range in.Files {
		if strings.HasPrefix(f.ContentType, "image/") {
			if u, err := url.Parse(f.URI); err == nil && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "data") {
				if v, err := codexapp.NewUserInput(codexapp.ImageUserInput{Type: codexapp.UserInputTypeImage, URL: &f.URI}); err == nil {
					out = append(out, v)
					continue
				}
			} else if path := localPath(f.URI); path != "" {
				if v, err := codexapp.NewUserInput(codexapp.LocalImageUserInput{Type: codexapp.UserInputTypeLocalImage, Path: path}); err == nil {
					out = append(out, v)
					continue
				}
			}
		}
		named = append(named, f)
	}
	return append([]codexapp.UserInput{codexapp.TextInput(withFiles(in.Text, named))}, out...)
}

// Interrupt cancels the running turn with turn/interrupt. The turn then
// completes with stop reason "interrupted" and the thread takes new prompts.
// With no turn running it does nothing.
func (s *codexSession) Interrupt(ctx context.Context) error {
	s.mu.Lock()
	thread, active := s.id, s.activeTurn
	s.mu.Unlock()
	if active == "" {
		return nil
	}
	return s.proc.TurnInterrupt(ctx, codexapp.TurnInterruptParams{ThreadID: thread, TurnID: active})
}

// Resolve answers a parked approval.
//
// Scope maps onto codex's session-scoped approval cache: ScopeSession and
// ScopeAlways both send acceptForSession (approved_for_session on the legacy
// methods, scope "session" for permission grants). Nothing here writes a
// persistent execpolicy rule, so ScopeAlways rounds down to the session.
// A denial is "decline", which lets the turn continue without the action.
func (s *codexSession) Resolve(ctx context.Context, requestID string, res Resolution) error {
	s.mu.Lock()
	p, ok := s.pending[requestID]
	if ok {
		delete(s.pending, requestID)
		delete(s.byRPC, p.rpcID)
	}
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("driver: no pending request %q", requestID)
	}

	allow := res.Decision == ap.InterruptResolutionAllow
	session := res.Scope == ScopeSession || res.Scope == ScopeAlways
	p.settle(approvalAnswer(p, allow, session, res.Reason))

	s.emit(ap.NewEvent(ap.AgentEventApprovalResolved, s.runID, s.chatID, ap.ApprovalResolvedPayload{
		ToolInvocationID: requestID,
		ToolName:         p.tool,
		Decision:         string(res.Decision),
		Reason:           res.Reason,
	}))
	return nil
}

// approvalAnswer builds the response body codex expects for the request kind.
//
// reason is only carried by the legacy methods, whose denial names a
// rejection; the item/* methods have no field for it.
func approvalAnswer(p *codexApproval, allow, session bool, reason string) any {
	switch p.method {
	case codexapp.MethodItemCommandExecutionRequestApproval:
		d := codexapp.CommandExecutionApprovalDecisionDecline
		if allow && session {
			d = codexapp.CommandExecutionApprovalDecisionAcceptForSession
		} else if allow {
			d = codexapp.CommandExecutionApprovalDecisionAccept
		}
		return codexapp.CommandExecutionRequestApprovalResponse{Decision: d}

	case codexapp.MethodItemFileChangeRequestApproval:
		d := codexapp.FileChangeApprovalDecisionDecline
		if allow && session {
			d = codexapp.FileChangeApprovalDecisionAcceptForSession
		} else if allow {
			d = codexapp.FileChangeApprovalDecisionAccept
		}
		return codexapp.FileChangeRequestApprovalResponse{Decision: d}

	case codexapp.MethodItemPermissionsRequestApproval:
		scope := codexapp.PermissionGrantScopeTurn
		if session {
			scope = codexapp.PermissionGrantScopeSession
		}
		var grant codexapp.GrantedPermissionProfile
		if allow {
			var req codexapp.PermissionsRequestApprovalParams
			if json.Unmarshal(p.params, &req) == nil {
				grant = codexapp.GrantedPermissionProfile{FileSystem: req.Permissions.FileSystem, Network: req.Permissions.Network}
			}
		}
		return codexapp.PermissionsRequestApprovalResponse{Permissions: grant, Scope: &scope}

	case codexapp.MethodExecCommandApproval, codexapp.MethodApplyPatchApproval:
		// Since codex 0.156 a denial is {"denied":{"rejection":...}}; it was
		// the bare string "denied" up to 0.137. Only turns started through the
		// legacy APIs raise these requests, and this driver starts turns with
		// turn/start, so the current shape is sent.
		if reason == "" {
			reason = "declined"
		}
		d := codexapp.ReviewDecision(mustJSON(codexapp.DeniedReviewDecision{Denied: codexapp.DeniedReviewDecisionDenied{Rejection: reason}}))
		if allow && session {
			d = codexapp.ReviewDecisionApprovedForSession
		} else if allow {
			d = codexapp.ReviewDecisionApproved
		}
		if p.method == codexapp.MethodExecCommandApproval {
			return codexapp.ExecCommandApprovalResponse{Decision: d}
		}
		return codexapp.ApplyPatchApprovalResponse{Decision: d}
	}
	return nil
}

// cancelAnswer is what a request gets when nobody will decide it: the session
// closed or codex withdrew it.
func cancelAnswer(p *codexApproval) any { return approvalAnswer(p, false, false, "cancelled") }

// Close ends the session. Parked approvals are declined, codex's stdin is
// closed, and once the process is gone, events not yet read are discarded and
// the channel closes. After Kill it releases the events Kill left queued.
func (s *codexSession) Close() error {
	err := s.shutdown()
	s.pump.stopNow()
	return err
}

// shutdown stops codex, declining parked approvals.
func (s *codexSession) shutdown() error {
	var err error
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closing = true
		pending := s.pending
		s.pending = map[string]*codexApproval{}
		s.byRPC = map[string]string{}
		s.mu.Unlock()
		s.cancelCalls(func(*codexToolCall) bool { return true })
		close(s.stop)
		for _, p := range pending {
			p.settle(cancelAnswer(p))
		}
		err = s.proc.Close()
	})
	// Codex was told to stop; how its exit status reads after that is not
	// something a caller can act on.
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil
	}
	return err
}

// Kill implements Killer. Codex gets no grace to finish writing its rollout.
// The session then ends as it does when codex crashes: an error event with
// code process_exited, then Events closes once the queued events are read.
// After Close it does nothing.
func (s *codexSession) Kill() error {
	_ = s.proc.Kill()
	<-s.watched
	return s.shutdown()
}

var _ Killer = (*codexSession)(nil)

// watch closes the event stream when codex exits on its own, which is the
// signal to a caller that no more work is coming.
func (s *codexSession) watch() {
	<-s.proc.Done()
	s.mu.Lock()
	closing := s.closing
	pending := s.pending
	s.pending = map[string]*codexApproval{}
	s.byRPC = map[string]string{}
	s.mu.Unlock()
	for _, p := range pending {
		p.settle(cancelAnswer(p))
	}
	s.cancelCalls(func(*codexToolCall) bool { return true })
	if !closing {
		msg := "codex app-server exited"
		if err := s.proc.Err(); err != nil {
			msg += ": " + err.Error()
		}
		msg = s.stderr.quote(msg)
		s.emit(ap.NewEvent(ap.AgentEventError, s.runID, s.chatID, ap.ErrorPayload{Message: msg, Code: "process_exited"}))
	}
	<-s.proc.Exited()
	s.pump.end()
	close(s.watched)
}

func (s *codexSession) emit(ev ap.AgentEvent) { s.pump.push(ev) }

// --- server requests ---

func (s *codexSession) onRequest(ctx context.Context, id json.RawMessage, method string, params json.RawMessage) (any, *codexapp.Error) {
	if method == codexapp.MethodItemToolCall {
		return s.runCallerTool(ctx, id, params)
	}
	var (
		key, turnID, tool string
		args              ap.StringEncodedMap
	)
	switch method {
	case codexapp.MethodItemCommandExecutionRequestApproval:
		var p codexapp.CommandExecutionRequestApprovalParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &codexapp.Error{Code: -32602, Message: err.Error()}
		}
		key, turnID, tool = deref(p.ApprovalID, p.ItemID), p.TurnID, codexapp.ThreadItemTypeCommandExecution
		args = ap.StringEncodedMap{"command": deref(p.Command, ""), "cwd": deref(p.Cwd, "")}
		if p.Kind != nil && *p.Kind != codexapp.CommandExecutionApprovalKindCommand {
			// writeStdin (codex 0.156): input for a terminal already running,
			// not a new command.
			args["kind"] = string(*p.Kind)
		}
		if p.Reason != nil {
			args["reason"] = *p.Reason
		}
	case codexapp.MethodItemFileChangeRequestApproval:
		var p codexapp.FileChangeRequestApprovalParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &codexapp.Error{Code: -32602, Message: err.Error()}
		}
		key, turnID, tool = p.ItemID, p.TurnID, codexapp.ThreadItemTypeFileChange
		args = ap.StringEncodedMap{}
		if p.Reason != nil {
			args["reason"] = *p.Reason
		}
		if p.GrantRoot != nil {
			args["grant_root"] = *p.GrantRoot
		}
	case codexapp.MethodItemPermissionsRequestApproval:
		var p codexapp.PermissionsRequestApprovalParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &codexapp.Error{Code: -32602, Message: err.Error()}
		}
		key, turnID, tool = p.ItemID, p.TurnID, "permissions"
		args = ap.StringEncodedMap{"cwd": p.Cwd}
		if raw, err := json.Marshal(p.Permissions); err == nil {
			args["permissions"] = string(raw)
		}
		if p.Reason != nil {
			args["reason"] = *p.Reason
		}
	case codexapp.MethodExecCommandApproval:
		var p codexapp.ExecCommandApprovalParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &codexapp.Error{Code: -32602, Message: err.Error()}
		}
		key, tool = deref(p.ApprovalID, p.CallID), codexapp.ThreadItemTypeCommandExecution
		args = ap.StringEncodedMap{"command": strings.Join(p.Command, " "), "cwd": p.Cwd}
	case codexapp.MethodApplyPatchApproval:
		var p codexapp.ApplyPatchApprovalParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &codexapp.Error{Code: -32602, Message: err.Error()}
		}
		key, tool = p.CallID, codexapp.ThreadItemTypeFileChange
		args = ap.StringEncodedMap{}
	default:
		s.backend.diagnose("codex made a request this client does not handle: " + method)
		return nil, &codexapp.Error{Code: codexapp.CodeMethodNotFound, Message: "not supported by this client: " + method}
	}

	p := &codexApproval{
		method: method,
		rpcID:  string(id),
		turnID: turnID,
		tool:   tool,
		params: params,
		answer: make(chan any, 1),
	}

	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return cancelAnswer(p), nil
	}
	if key == "" {
		key = "request-" + string(id)
	}
	if _, taken := s.pending[key]; taken {
		key = key + "#" + string(id)
	}
	s.pending[key] = p
	s.byRPC[p.rpcID] = key
	s.mu.Unlock()

	s.emit(ap.NewEvent(ap.AgentEventApprovalRequired, s.runID, s.chatID, ap.ApprovalRequiredPayload{
		ToolInvocationID: key,
		ToolName:         tool,
		Arguments:        args,
		Reason:           ap.InterruptReasonToolApproval,
		SubagentID:       s.childOf(params),
	}))

	select {
	case v := <-p.answer:
		return v, nil
	case <-ctx.Done():
		s.drop(key)
		return cancelAnswer(p), nil
	}
}

// runCallerTool answers item/tool/call, codex calling one of
// SessionConfig.Tools. The caller runs it in CallTool, so it raises no
// approval; tool.started and tool.completed come from codex's dynamicToolCall
// item. ctx ends when codex withdraws the request, the turn ends or the
// session closes.
func (s *codexSession) runCallerTool(ctx context.Context, id json.RawMessage, params json.RawMessage) (any, *codexapp.Error) {
	var p codexapp.DynamicToolCallParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &codexapp.Error{Code: -32602, Message: err.Error()}
	}
	if s.callTool == nil {
		return codexToolResult(ToolOutput{Text: "this session has no caller tools", IsError: true}), nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	rpc := string(id)
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return codexToolResult(ToolOutput{Text: "the session closed", IsError: true}), nil
	}
	s.calls[rpc] = &codexToolCall{turnID: p.TurnID, cancel: cancel}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.calls, rpc)
		s.mu.Unlock()
	}()

	args := p.Arguments
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	out, err := s.callTool(ctx, ToolCall{ToolInvocationID: p.CallID, Name: p.Tool, Arguments: args})
	if err != nil {
		return codexToolResult(ToolOutput{Text: err.Error(), IsError: true}), nil
	}
	return codexToolResult(out), nil
}

// codexToolResult is a caller tool's output as codex content items: the text,
// then each image as a data URL.
func codexToolResult(out ToolOutput) codexapp.DynamicToolCallResponse {
	var items []codexapp.DynamicToolCallOutputContentItem
	if out.Text != "" || len(out.Images) == 0 {
		item, _ := codexapp.NewDynamicToolCallOutputContentItem(codexapp.InputTextDynamicToolCallOutputContentItem{
			Type: codexapp.DynamicToolCallOutputContentItemTypeInputText, Text: out.Text,
		})
		items = append(items, item)
	}
	for _, img := range out.Images {
		item, _ := codexapp.NewDynamicToolCallOutputContentItem(codexapp.InputImageDynamicToolCallOutputContentItem{
			Type:     codexapp.DynamicToolCallOutputContentItemTypeInputImage,
			ImageURL: "data:" + img.MimeType + ";base64," + base64.StdEncoding.EncodeToString(img.Data),
		})
		items = append(items, item)
	}
	return codexapp.DynamicToolCallResponse{ContentItems: items, Success: !out.IsError}
}

// cancelCalls ends the context of the caller tools that match.
func (s *codexSession) cancelCalls(match func(*codexToolCall) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.calls {
		if match(c) {
			c.cancel()
		}
	}
}

func (s *codexSession) drop(key string) {
	s.mu.Lock()
	if p, ok := s.pending[key]; ok {
		delete(s.byRPC, p.rpcID)
		delete(s.pending, key)
	}
	s.mu.Unlock()
}

// withdraw releases approvals codex no longer waits for, and tells the caller
// so a prompt on someone's screen does not stay open for nothing.
func (s *codexSession) withdraw(match func(*codexApproval) bool, reason string) {
	s.mu.Lock()
	var gone []string
	var ps []*codexApproval
	for key, p := range s.pending {
		if match(p) {
			gone = append(gone, key)
			ps = append(ps, p)
			delete(s.pending, key)
			delete(s.byRPC, p.rpcID)
		}
	}
	s.mu.Unlock()
	for i, key := range gone {
		ps[i].settle(cancelAnswer(ps[i]))
		s.emit(ap.NewEvent(ap.AgentEventApprovalResolved, s.runID, s.chatID, ap.ApprovalResolvedPayload{
			ToolInvocationID: key,
			ToolName:         ps[i].tool,
			Decision:         "cancelled",
			Reason:           reason,
		}))
	}
}

// --- notifications ---

func (s *codexSession) onNotification(method string, params json.RawMessage) {
	s.mu.Lock()
	thread := s.id
	s.mu.Unlock()

	// Every notification about a turn or item names its thread. Codex can
	// run sub-agent threads in the same process; their progress is not ours.
	var head struct {
		ThreadID string `json:"threadId"`
	}
	_ = json.Unmarshal(params, &head)
	if head.ThreadID != "" && thread != "" && head.ThreadID != thread {
		s.onChildNotification(head.ThreadID, method, params)
		return
	}

	switch method {
	case codexapp.MethodTurnStarted:
		var n codexapp.TurnStartedNotification
		if json.Unmarshal(params, &n) != nil {
			return
		}
		s.mu.Lock()
		s.activeTurn = n.Turn.ID
		s.turnIndex++
		s.toolCount, s.hasOutput, s.turnError, s.turnAuth = 0, false, "", false
		index := s.turnIndex
		s.mu.Unlock()
		s.emit(ap.NewEvent(ap.AgentEventTurnStarted, s.runID, s.chatID, ap.TurnStartedPayload{TurnIndex: index, Model: s.model}))

	case codexapp.MethodTurnCompleted:
		var n codexapp.TurnCompletedNotification
		if json.Unmarshal(params, &n) != nil {
			return
		}
		s.mu.Lock()
		if s.activeTurn == n.Turn.ID || s.activeTurn == "" {
			s.activeTurn = ""
		}
		s.lastCompleted = n.Turn.ID
		index, tools, output, lastErr, authErr := s.turnIndex, s.toolCount, s.hasOutput, s.turnError, s.turnAuth
		open := s.openTools
		s.openTools = map[string]string{}
		s.mu.Unlock()
		turnID := n.Turn.ID
		s.withdraw(func(p *codexApproval) bool { return p.turnID == turnID }, "turn ended")
		s.cancelCalls(func(c *codexToolCall) bool { return c.turnID == turnID })
		status := ap.TurnUsageComplete
		if n.Turn.Status != codexapp.TurnStatusCompleted {
			status = ap.TurnUsagePartial
		}
		s.mu.Lock()
		turn := s.usage.End(status)
		s.mu.Unlock()
		s.emit(ap.NewEvent(ap.AgentEventUsageUpdated, s.runID, s.chatID, turn))
		for id, name := range open {
			s.emit(ap.NewEvent(ap.AgentEventToolCompleted, s.runID, s.chatID, ap.ToolCompletedPayload{
				ToolInvocationID: id,
				ToolName:         name,
				Status:           ap.ToolInvocationStatusCancelled,
			}))
		}

		if n.Turn.Status == codexapp.TurnStatusFailed {
			msg := lastErr
			if n.Turn.Error != nil && n.Turn.Error.Message != "" {
				msg = n.Turn.Error.Message
			}
			if msg == "" {
				msg = "codex turn failed"
			}
			p := ap.ErrorPayload{Message: msg, Code: "turn_failed"}
			if authErr || (n.Turn.Error != nil && codexUnauthorized(*n.Turn.Error)) {
				p.Code, p.EnvVar = ap.ErrorCodeLoginRequired, harness.CredentialEnvInUse("codex", s.backend.Env)
			}
			s.emit(ap.NewEvent(ap.AgentEventError, s.runID, s.chatID, p))
			return
		}
		s.emit(ap.NewEvent(ap.AgentEventTurnCompleted, s.runID, s.chatID, ap.TurnCompletedPayload{
			TurnIndex:  index,
			ToolCount:  tools,
			HasOutput:  output,
			StopReason: string(n.Turn.Status),
		}))

	case codexapp.MethodItemAgentMessageDelta:
		var n codexapp.AgentMessageDeltaNotification
		if json.Unmarshal(params, &n) != nil || n.Delta == "" {
			return
		}
		s.mu.Lock()
		s.hasOutput = true
		s.mu.Unlock()
		s.emit(ap.NewEvent(ap.AgentEventContentDelta, s.runID, s.chatID, ap.ContentDeltaPayload{Kind: ap.ContentDeltaText, Delta: n.Delta}))

	case codexapp.MethodItemReasoningTextDelta:
		var n codexapp.ReasoningTextDeltaNotification
		if json.Unmarshal(params, &n) == nil && n.Delta != "" {
			s.emit(ap.NewEvent(ap.AgentEventContentDelta, s.runID, s.chatID, ap.ContentDeltaPayload{Kind: ap.ContentDeltaReasoning, Delta: n.Delta}))
		}

	case codexapp.MethodItemReasoningSummaryTextDelta:
		var n codexapp.ReasoningSummaryTextDeltaNotification
		if json.Unmarshal(params, &n) == nil && n.Delta != "" {
			s.emit(ap.NewEvent(ap.AgentEventContentDelta, s.runID, s.chatID, ap.ContentDeltaPayload{Kind: ap.ContentDeltaReasoning, Delta: n.Delta}))
		}

	case codexapp.MethodItemStarted:
		var n codexapp.ItemStartedNotification
		if json.Unmarshal(params, &n) != nil {
			return
		}
		if p, ok := toolStarted(n.Item); ok {
			s.mu.Lock()
			s.toolCount++
			s.openTools[p.ToolInvocationID] = p.ToolName
			s.mu.Unlock()
			s.emit(ap.NewEvent(ap.AgentEventToolStarted, s.runID, s.chatID, p))
		}
		s.onCollab(n.Item)

	case codexapp.MethodItemCompleted:
		var n codexapp.ItemCompletedNotification
		if json.Unmarshal(params, &n) != nil {
			return
		}
		if p, ok := toolCompleted(n.Item); ok {
			s.mu.Lock()
			delete(s.openTools, p.ToolInvocationID)
			s.mu.Unlock()
			s.emit(ap.NewEvent(ap.AgentEventToolCompleted, s.runID, s.chatID, p))
		}
		s.onCollab(n.Item)

	case codexapp.MethodThreadTokenUsageUpdated:
		var n codexapp.ThreadTokenUsageUpdatedNotification
		if json.Unmarshal(params, &n) != nil {
			return
		}
		// The turn's usage goes out when it ends; each update moves the
		// window's fill.
		s.mu.Lock()
		s.usage.Add(n.TokenUsage)
		s.mu.Unlock()
		s.emit(ap.NewEvent(ap.AgentEventContextUpdated, s.runID, s.chatID, codexusage.Context(n.TokenUsage)))

	case codexapp.MethodAccountRateLimitsUpdated:
		var n codexapp.AccountRateLimitsUpdatedNotification
		if json.Unmarshal(params, &n) != nil {
			return
		}
		if u, ok := codexusage.Update(n); ok {
			s.mu.Lock()
			if s.pushed == nil {
				s.pushed = map[string]bool{}
			}
			for _, w := range u.Windows {
				s.pushed[w.ID] = true
			}
			s.mu.Unlock()
			s.emit(ap.NewEvent(ap.AgentEventLimitsUpdated, s.runID, s.chatID, u))
		}

	case codexapp.MethodThreadCompacted:
		s.emit(ap.NewEvent(ap.AgentEventContextCompacted, s.runID, s.chatID, ap.ContextCompactedPayload{}))

	case codexapp.MethodServerRequestResolved:
		var n codexapp.ServerRequestResolvedNotification
		if json.Unmarshal(params, &n) != nil {
			return
		}
		rpc := string(n.RequestID)
		s.mu.Lock()
		_, stillPending := s.byRPC[rpc]
		if c, running := s.calls[rpc]; running {
			c.cancel()
		}
		s.mu.Unlock()
		if stillPending {
			s.withdraw(func(p *codexApproval) bool { return p.rpcID == rpc }, "codex withdrew the request")
		}

	case codexapp.MethodError:
		var n codexapp.ErrorNotification
		if json.Unmarshal(params, &n) != nil {
			return
		}
		if n.WillRetry {
			s.backend.diagnose("codex will retry after: " + n.Error.Message)
			return
		}
		s.mu.Lock()
		s.turnError = n.Error.Message
		s.turnAuth = s.turnAuth || codexUnauthorized(n.Error)
		s.mu.Unlock()
		s.backend.diagnose("codex reported: " + n.Error.Message)

	case codexapp.MethodWarning:
		var n codexapp.WarningNotification
		if json.Unmarshal(params, &n) == nil {
			s.backend.diagnose("codex warning: " + n.Message)
		}

	case codexapp.MethodConfigWarning:
		var n codexapp.ConfigWarningNotification
		if json.Unmarshal(params, &n) == nil {
			s.backend.diagnose("codex config warning: " + n.Summary)
		}
	}
	// Anything else, known or not, carries nothing the lifecycle models.
}

// onCollab reports the subagents a collab call spawned and the states it
// reports for them.
func (s *codexSession) onCollab(item codexapp.ThreadItem) {
	c, ok := item.AsCollabAgentToolCallThreadItem()
	if !ok {
		return
	}
	for _, p := range subagentcodex.Spawned(c) {
		s.mu.Lock()
		if s.children == nil {
			s.children = map[string]ap.SubagentStatus{}
		}
		_, known := s.children[p.SubagentID]
		if !known {
			s.children[p.SubagentID] = ap.SubagentRunning
		}
		s.mu.Unlock()
		if !known {
			s.emit(ap.NewEvent(ap.AgentEventSubagentStarted, s.runID, s.chatID, p))
		}
	}
	for id, st := range c.AgentsStates {
		status := subagentcodex.Status(st.Status)
		s.mu.Lock()
		prev, known := s.children[id]
		if !known || status == "" || prev == status || prev.Ended() {
			s.mu.Unlock()
			continue
		}
		s.children[id] = status
		s.mu.Unlock()
		msg := deref(st.Message, "")
		if status.Ended() {
			p := ap.SubagentCompletedPayload{SubagentID: id, Status: status, Summary: msg}
			if status == ap.SubagentFailed {
				p.Summary, p.Error = "", msg
			}
			s.emit(ap.NewEvent(ap.AgentEventSubagentCompleted, s.runID, s.chatID, p))
			continue
		}
		s.emit(ap.NewEvent(ap.AgentEventSubagentUpdated, s.runID, s.chatID, ap.SubagentUpdatedPayload{SubagentID: id, Status: status, Summary: msg}))
	}
}

// onChildNotification takes a notification from another thread: a spawned
// agent's, reported as its subagent, or one this session did not spawn,
// which is not ours.
func (s *codexSession) onChildNotification(thread, method string, params json.RawMessage) {
	s.mu.Lock()
	_, ours := s.children[thread]
	s.mu.Unlock()
	if !ours {
		return
	}
	switch method {
	case codexapp.MethodThreadTokenUsageUpdated:
		var n codexapp.ThreadTokenUsageUpdatedNotification
		if json.Unmarshal(params, &n) == nil {
			s.emit(ap.NewEvent(ap.AgentEventSubagentUpdated, s.runID, s.chatID, ap.SubagentUpdatedPayload{
				SubagentID: thread, Usage: subagentcodex.Usage(n.TokenUsage),
			}))
		}
	case codexapp.MethodTurnStarted:
		s.setChildStatus(thread, ap.SubagentUpdatedPayload{SubagentID: thread, Status: ap.SubagentRunning})
	case codexapp.MethodTurnCompleted:
		var n codexapp.TurnCompletedNotification
		if json.Unmarshal(params, &n) == nil {
			s.setChildStatus(thread, subagentcodex.TurnDone(thread, n.Turn))
		}
	case codexapp.MethodItemAgentMessageDelta:
		var n codexapp.AgentMessageDeltaNotification
		if s.backend.SubagentOutput && json.Unmarshal(params, &n) == nil && n.Delta != "" {
			s.emit(ap.NewEvent(ap.AgentEventContentDelta, s.runID, s.chatID, ap.ContentDeltaPayload{
				Kind: ap.ContentDeltaText, Delta: n.Delta, SubagentID: thread,
			}))
		}
	case codexapp.MethodItemStarted:
		var n codexapp.ItemStartedNotification
		if s.backend.SubagentOutput && json.Unmarshal(params, &n) == nil {
			if p, ok := toolStarted(n.Item); ok {
				p.SubagentID = thread
				s.emit(ap.NewEvent(ap.AgentEventToolStarted, s.runID, s.chatID, p))
			}
		}
	case codexapp.MethodItemCompleted:
		var n codexapp.ItemCompletedNotification
		if s.backend.SubagentOutput && json.Unmarshal(params, &n) == nil {
			if p, ok := toolCompleted(n.Item); ok {
				p.SubagentID = thread
				s.emit(ap.NewEvent(ap.AgentEventToolCompleted, s.runID, s.chatID, p))
			}
		}
	}
}

// setChildStatus reports a spawned agent's progress, unless it has ended.
func (s *codexSession) setChildStatus(thread string, p ap.SubagentUpdatedPayload) {
	s.mu.Lock()
	prev := s.children[thread]
	if prev.Ended() {
		s.mu.Unlock()
		return
	}
	s.children[thread] = p.Status
	s.mu.Unlock()
	s.emit(ap.NewEvent(ap.AgentEventSubagentUpdated, s.runID, s.chatID, p))
}

// childOf is the spawned agent a server request comes from, by the thread
// it names; empty for this session's own thread.
func (s *codexSession) childOf(params json.RawMessage) string {
	var head struct {
		ThreadID       string `json:"threadId"`
		ConversationID string `json:"conversationId"`
	}
	_ = json.Unmarshal(params, &head)
	id := head.ThreadID
	if id == "" {
		id = head.ConversationID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.children[id]; ok {
		return id
	}
	return ""
}

// readAccount reports the account the server runs as and its plan's limits,
// once, when the session opens. codex pushes changes to the limits after
// that; failing to read them is not the session's failure.
func (s *codexSession) readAccount() {
	ctx, cancel := context.WithTimeout(context.Background(), codexusage.ProbeTimeout)
	defer cancel()
	var acct codexapp.GetAccountResponse
	if err := s.proc.Call(ctx, codexapp.MethodAccountRead, codexapp.GetAccountParams{}, &acct); err != nil {
		s.backend.diagnose("codex account/read: " + err.Error())
		return
	}
	a := codexusage.Account(acct)
	s.emit(ap.NewEvent(ap.AgentEventAccountUpdated, s.runID, s.chatID, ap.AccountUpdatedPayload{Account: a}))
	if a.Type != ap.AccountSubscription {
		return
	}
	var rl codexapp.GetAccountRateLimitsResponse
	if err := s.proc.Call(ctx, codexapp.MethodAccountRateLimitsRead, nil, &rl); err != nil {
		s.backend.diagnose("codex account/rateLimits/read: " + err.Error())
		return
	}
	var fresh []ap.UsageWindow
	s.mu.Lock()
	for _, w := range codexusage.Limits(rl, time.Now()).Windows {
		if !s.pushed[w.ID] {
			fresh = append(fresh, w)
		}
	}
	s.mu.Unlock()
	if len(fresh) > 0 {
		s.emit(ap.NewEvent(ap.AgentEventLimitsUpdated, s.runID, s.chatID, ap.LimitsUpdatedPayload{Windows: fresh}))
	}
}

// toolStarted maps the items that are tool use. Messages, reasoning and the
// user's own input are not.
func toolStarted(item codexapp.ThreadItem) (ap.ToolStartedPayload, bool) {
	p := ap.ToolStartedPayload{ToolName: item.Type}
	switch item.Type {
	case codexapp.ThreadItemTypeCommandExecution:
		v, ok := item.AsCommandExecutionThreadItem()
		if !ok {
			return p, false
		}
		p.ToolInvocationID, p.DisplayName = v.ID, v.Command
		p.Arguments = ap.StringEncodedMap{"command": v.Command, "cwd": v.Cwd}
	case codexapp.ThreadItemTypeFileChange:
		v, ok := item.AsFileChangeThreadItem()
		if !ok {
			return p, false
		}
		paths := make([]string, 0, len(v.Changes))
		for _, c := range v.Changes {
			paths = append(paths, c.Path)
		}
		p.ToolInvocationID, p.DisplayName = v.ID, strings.Join(paths, ", ")
		p.Arguments = ap.StringEncodedMap{"paths": paths}
	case codexapp.ThreadItemTypeMCPToolCall:
		v, ok := item.AsMcpToolCallThreadItem()
		if !ok {
			return p, false
		}
		p.ToolInvocationID, p.ToolName, p.DisplayName = v.ID, v.Tool, v.Server+"/"+v.Tool
		p.Arguments = codexArguments(v.Arguments)
	case codexapp.ThreadItemTypeDynamicToolCall:
		v, ok := item.AsDynamicToolCallThreadItem()
		if !ok {
			return p, false
		}
		p.ToolInvocationID, p.ToolName, p.DisplayName = v.ID, v.Tool, v.Tool
		p.Arguments = codexArguments(v.Arguments)
	case codexapp.ThreadItemTypeWebSearch:
		v, ok := item.AsWebSearchThreadItem()
		if !ok {
			return p, false
		}
		p.ToolInvocationID, p.DisplayName = v.ID, v.Query
		p.Arguments = ap.StringEncodedMap{"query": v.Query}
	case codexapp.ThreadItemTypeCollabAgentToolCall:
		// Spawning, messaging or waiting on another agent; a spawn starts a
		// subagent (subagent.started names this call as its parent).
		v, ok := item.AsCollabAgentToolCallThreadItem()
		if !ok {
			return p, false
		}
		p.ToolInvocationID, p.ToolName = v.ID, string(v.Tool)
		p.Arguments = ap.StringEncodedMap{"agents": v.ReceiverThreadIDs}
		if v.Prompt != nil {
			p.DisplayName = *v.Prompt
			p.Arguments["prompt"] = *v.Prompt
		}
		if v.Model != nil {
			p.Arguments["model"] = *v.Model
		}
	default:
		return p, false
	}
	return p, true
}

func toolCompleted(item codexapp.ThreadItem) (ap.ToolCompletedPayload, bool) {
	p := ap.ToolCompletedPayload{ToolName: item.Type}
	switch item.Type {
	case codexapp.ThreadItemTypeCommandExecution:
		v, ok := item.AsCommandExecutionThreadItem()
		if !ok {
			return p, false
		}
		p.ToolInvocationID, p.Status, p.Result = v.ID, itemStatus(string(v.Status)), deref(v.AggregatedOutput, "")
		if v.DurationMs != nil {
			p.DurationMs = *v.DurationMs
		}
	case codexapp.ThreadItemTypeFileChange:
		v, ok := item.AsFileChangeThreadItem()
		if !ok {
			return p, false
		}
		p.ToolInvocationID, p.Status = v.ID, itemStatus(string(v.Status))
	case codexapp.ThreadItemTypeMCPToolCall:
		v, ok := item.AsMcpToolCallThreadItem()
		if !ok {
			return p, false
		}
		p.ToolInvocationID, p.ToolName, p.Status = v.ID, v.Tool, itemStatus(string(v.Status))
		if v.Error != nil {
			p.Result = v.Error.Message
		} else if v.Result != nil {
			if raw, err := json.Marshal(v.Result.Content); err == nil {
				p.Result = string(raw)
			}
		}
		if v.DurationMs != nil {
			p.DurationMs = *v.DurationMs
		}
	case codexapp.ThreadItemTypeDynamicToolCall:
		v, ok := item.AsDynamicToolCallThreadItem()
		if !ok {
			return p, false
		}
		p.ToolInvocationID, p.ToolName, p.Status = v.ID, v.Tool, itemStatus(string(v.Status))
		var text []string
		for _, c := range v.ContentItems {
			if t, ok := c.AsInputTextDynamicToolCallOutputContentItem(); ok {
				text = append(text, t.Text)
			}
		}
		p.Result = strings.Join(text, "\n")
		if v.DurationMs != nil {
			p.DurationMs = *v.DurationMs
		}
	case codexapp.ThreadItemTypeWebSearch:
		v, ok := item.AsWebSearchThreadItem()
		if !ok {
			return p, false
		}
		p.ToolInvocationID, p.Status = v.ID, ap.ToolInvocationStatusCompleted
	case codexapp.ThreadItemTypeCollabAgentToolCall:
		v, ok := item.AsCollabAgentToolCallThreadItem()
		if !ok {
			return p, false
		}
		p.ToolInvocationID, p.ToolName, p.Status = v.ID, string(v.Tool), itemStatus(string(v.Status))
	default:
		return p, false
	}
	if !p.Status.IsTerminal() {
		return p, false
	}
	return p, true
}

// itemStatus maps codex's item statuses. "declined" is a person saying no,
// which is a cancellation rather than a failure of the tool.
func itemStatus(s string) ap.ToolInvocationStatus {
	switch s {
	case "inProgress":
		return ap.ToolInvocationStatusInProgress
	case "completed":
		return ap.ToolInvocationStatusCompleted
	case "declined":
		return ap.ToolInvocationStatusCancelled
	default:
		return ap.ToolInvocationStatusFailed
	}
}

func deref(p *string, fallback string) string {
	if p == nil || *p == "" {
		return fallback
	}
	return *p
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// codexArguments decodes a tool's JSON arguments, keeping non-object values
// under "value" rather than dropping them.
func codexArguments(raw json.RawMessage) ap.StringEncodedMap {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var m ap.StringEncodedMap
	if json.Unmarshal(raw, &m) == nil {
		return m
	}
	var v any
	if json.Unmarshal(raw, &v) == nil {
		return ap.StringEncodedMap{"value": v}
	}
	return nil
}

// codexUnauthorizedRe is the error codex reports when it has no login or a
// rejected one (measured on 0.169.0 with no login: "unexpected status 401
// Unauthorized: Missing bearer or basic authentication in header").
var codexUnauthorizedRe = regexp.MustCompile(`\b401 Unauthorized\b`)

// codexUnauthorized reports whether a turn error is a missing or rejected
// login.
func codexUnauthorized(e codexapp.TurnError) bool {
	return bytes.Equal(bytes.TrimSpace([]byte(e.CodexErrorInfo)), []byte(codexapp.CodexErrorInfoUnauthorized)) ||
		codexUnauthorizedRe.MatchString(e.Message)
}
