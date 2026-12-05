package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/inference-sh/agentprotocol/harness"
	"github.com/inference-sh/agentprotocol/internal/mcptools"
	"github.com/inference-sh/agentprotocol/mcpbridge"
	ap "github.com/inference-sh/agentprotocol/model"
	"github.com/inference-sh/agentprotocol/protocol/acp"
	acpusage "github.com/inference-sh/agentprotocol/report/usage/acp"
)

// KindACP names the ACP backend.
const KindACP = string(harness.DriverACP)

// ACPBackend runs agents that speak the Agent Client Protocol as local
// processes: Claude Code, Codex, Gemini CLI, Cursor, Grok.
//
// The credential never passes through here. The agent is already logged in as
// the user; selecting which account it uses is a matter of pointing its own
// config-directory variable at a profile, which is what Env is for.
//
// The client offers the agent no filesystem: fs/read_text_file and
// fs/write_text_file are not advertised, so the agent reads and writes the
// working directory itself. This is deliberate. Serving those calls would put
// this process between the agent and the user's files for no gain when both
// run on the same machine.
//
// An agent that exits on its own ends the session the way Kill does: a turn
// still running reports an error with code process_exited, and Events closes.
type ACPBackend struct {
	// Command and Args launch the agent in ACP mode.
	Command string
	Args    []string

	// AutoApproveArgs are appended to Args for a session opened with
	// ApprovalsSkip: the agent's own flag for not asking
	// (harness.Harness.ACPAutoApproveArgs). Empty means the agent has none,
	// and such a session has the backend allow each request instead.
	AutoApproveArgs []string

	// Images sends an attached image as an image block, to an agent that
	// also declares promptCapabilities.image; without it every file is named
	// in the prompt text. It is Capabilities.Images, set from
	// harness.Harness.ACPImages, which records that the image was measured
	// reaching the model: the declaration alone has been wrong.
	Images bool

	// Env is the child environment, and is where an account profile is
	// selected. Nil inherits the parent's.
	Env []string

	// Stderr receives the agent's stderr as it is written. Nil keeps only a
	// short tail. The tail is kept either way and quoted in the error when
	// Open fails, when the agent exits mid-turn and when a prompt gets no
	// answer (FirstEventTimeout): it is usually the only clue to why.
	Stderr io.Writer

	// ClientName identifies us to the agent during the handshake.
	ClientName string

	// ClientVersion is reported alongside ClientName.
	ClientVersion string

	// OnDiagnostic receives protocol-level problems that did not fail the
	// session: an error the agent could not attribute to any request, or a
	// method this client does not implement.
	//
	// These deliberately do not become events. An event of type error would
	// mark the run failed, and these are not failures; kiro rejects
	// session/close and finishes its work perfectly well. But discarding them
	// is how kiro's behaviour stayed invisible for months, so they are offered
	// here instead, and the caller decides whether that means a log line, a
	// counter, or something a person actually sees.
	//
	// Nil discards, which is a choice rather than an accident. Recorded and
	// seen are not the same thing.
	OnDiagnostic func(string)

	// EmitReplay publishes the history a resumed session replays as ordinary
	// events, rather than discarding it.
	//
	// Off by default: replayed updates describe work that already happened,
	// and a run that announces them looks like it is doing that work now.
	// Turn it on when the caller is building the conversation from scratch
	// and genuinely wants the history.
	EmitReplay bool

	// ReplayIdleGap is how long a resuming agent's replay must stay quiet
	// before the session counts as rebuilt. Zero means acp's default.
	ReplayIdleGap time.Duration

	// LoadTimeout bounds a whole resume. Zero means acp's default.
	LoadTimeout time.Duration

	// FirstEventTimeout bounds how long a prompt may wait for the agent's
	// first sign of work: a message, thought, tool call or plan update, a
	// permission request, or the prompt's own response. When it passes
	// with none of them, the turn fails with an error event of code
	// no_response (the message quotes the agent's stderr tail) and
	// session/cancel is sent; the session stays open for the caller to
	// Close or Kill. An agent waiting on a backend that will never answer
	// otherwise leaves the turn open for acp's whole-prompt timeout.
	//
	// Only the time to the first sign is bounded; after it the turn runs as
	// long as the agent works. Session bookkeeping updates (available
	// commands, mode, usage, config options) and echoes of the user's own
	// prompt do not count: agents send those without the model having
	// started. Zero means DefaultFirstEventTimeout; negative disables the
	// bound.
	//
	// initialize and session/new are bounded separately, by acp's
	// DefaultCallTimeout, and a resume by LoadTimeout.
	FirstEventTimeout time.Duration

	// Extension builds the adapter of the agent's own extensions of ACP for
	// each session (ACPExtension); nil for an agent without. ForHarness sets
	// it from harness.Harness.ACPExtension.
	Extension func() ACPExtension

	// ToolServerName names the MCP server SessionConfig.Tools are offered
	// through. Agents prefix each tool with it in their own way
	// (mcp__<name>__<tool>, <name>_<tool>); events and CallTool use the
	// bare name. Empty means DefaultACPToolServer.
	ToolServerName string

	// StdioBridge is the command (argv) that runs mcpbridge in the host's
	// binary, usually os.Executable() of a program whose main calls
	// mcpbridge.Main. An agent whose initialize does not declare
	// mcpCapabilities.http gets SessionConfig.Tools as a stdio server running
	// it, pointed at the loopback server through its environment. Without
	// it, Open refuses such an agent when there are Tools.
	StdioBridge []string
}

// toolServer is how the agent reaches the caller tools: the loopback server
// itself when the agent dials HTTP MCP, or else a stdio StdioBridge to it.
func (b *ACPBackend) toolServer(agentHTTP bool, tools *acpCallerTools) (acp.MCPServer, error) {
	if agentHTTP {
		return acp.MCPServer{
			Type:    "http",
			Name:    tools.server,
			URL:     tools.loopback.URL,
			Headers: map[string]string{"Authorization": tools.loopback.Header()},
		}, nil
	}
	if len(b.StdioBridge) == 0 {
		return acp.MCPServer{}, fmt.Errorf("driver: this agent takes only stdio MCP servers (its initialize does not declare mcpCapabilities.http), and SessionConfig.Tools need ACPBackend.StdioBridge to reach it")
	}
	return acp.MCPServer{
		Name:    tools.server,
		Command: b.StdioBridge[0],
		Args:    append([]string(nil), b.StdioBridge[1:]...),
		Env:     mcpbridge.Env(tools.loopback.URL, tools.loopback.Header()),
	}, nil
}

// DefaultACPToolServer is the MCP server name SessionConfig.Tools are offered
// under.
const DefaultACPToolServer = "tools"

func (b *ACPBackend) toolServerName() string {
	if b.ToolServerName != "" {
		return b.ToolServerName
	}
	return DefaultACPToolServer
}

// DefaultFirstEventTimeout is ACPBackend.FirstEventTimeout's default.
//
// Measured in harness-test's container against its mock model (2026-09-25,
// the 13 ACP agents at their latest release, two runs, one prompt per run
// and a second for droid, gemini, grok and qwen), the first sign of work
// came 0.01s to 2.07s after session/prompt (cursor slowest, then opencode at
// 1.32s); session/new took at most 2.53s (hermes). A
// real model adds its own time to first token, and an agent may start MCP
// servers or index the repository before it sends anything, so the default
// is some sixty times the slowest measurement: it exists to turn a turn that
// would never end into an error, not to police slow ones.
const DefaultFirstEventTimeout = 2 * time.Minute

// CodeNoResponse is the error code of a turn the agent never started
// answering within ACPBackend.FirstEventTimeout.
const CodeNoResponse = "no_response"

// Kind implements Backend.
func (b *ACPBackend) Kind() string { return KindACP }

// diagnose reports a non-fatal protocol problem, if anyone is listening.
func (b *ACPBackend) diagnose(msg string) {
	if b.OnDiagnostic != nil {
		b.OnDiagnostic(msg)
	}
}

// Capabilities implements Backend.
//
// Resume is true in the sense that the call is worth making: every agent
// measured accepts session/load into a new process after a clean close. It is
// not a guarantee. Loads have been seen to fail for the same agent depending
// on how the previous process ended and whether it had been reaped, and a
// load that succeeds may still have restored nothing — the diagnostic says
// which. Offer resuming; do not assume the context survived.
//
// Tools: SessionConfig.Tools are served on a loopback HTTP MCP server
// (127.0.0.1, a bearer token per session) declared in session/new or
// session/load, and run by SessionConfig.CallTool with no approval-required
// event. An agent whose initialize does not declare mcpCapabilities.http
// gets them as a stdio server running StdioBridge, which carries its stdio
// to the loopback server; without a StdioBridge, Open fails for it. An MCP server named in Metadata (mcp_url, mcp_name,
// mcp_token) is declared alongside it, behind the agent's usual approvals.
//
// OnlyCallerTools is false: ACP has no request that turns an agent's own
// tools off.
func (b *ACPBackend) Capabilities() Capabilities {
	return Capabilities{
		Steer:     false,
		Approvals: true,
		Interrupt: true,
		Resume:    true,
		Tools:     true,
		Images:    b.Images,
	}
}

// Open launches the agent and opens a session.
func (b *ACPBackend) Open(ctx context.Context, cfg SessionConfig) (Session, error) {
	if b.Command == "" {
		return nil, errors.New("driver: ACPBackend has no command")
	}
	if err := checkCallerTools(cfg, b.Capabilities()); err != nil {
		return nil, err
	}
	var tools *acpCallerTools
	if len(cfg.Tools) > 0 {
		server, err := callerToolServer(cfg.Tools, cfg.CallTool)
		if err != nil {
			return nil, err
		}
		lb, err := mcptools.Listen(server)
		if err != nil {
			return nil, fmt.Errorf("driver: serve caller tools: %w", err)
		}
		tools = newACPCallerTools(b.toolServerName(), lb, cfg.Tools)
	}
	sess, err := b.open(ctx, cfg, tools)
	if err != nil && tools != nil {
		_ = tools.loopback.Close()
	}
	return sess, err
}

func (b *ACPBackend) open(ctx context.Context, cfg SessionConfig, tools *acpCallerTools) (Session, error) {
	args := b.Args
	if cfg.Approvals == ApprovalsSkip {
		args = append(append([]string(nil), b.Args...), b.AutoApproveArgs...)
	}

	s := &acpSession{
		autoAllow: cfg.Approvals == ApprovalsSkip && len(b.AutoApproveArgs) == 0,
		images:    b.Images,
		runID:     cfg.RunID,
		chatID:    cfg.ChatID,
		pump:      newEventPump(),
		pending:   make(map[string]*pendingRequest),

		emitReplay: b.EmitReplay,
		firstEvent: b.FirstEventTimeout,
		diagnose:   b.diagnose,
		waiting:    make(map[chan struct{}]struct{}),
		tools:      tools,
	}
	if s.firstEvent == 0 {
		s.firstEvent = DefaultFirstEventTimeout
	}
	if b.Extension != nil {
		s.ext = b.Extension()
	}

	name := b.ClientName
	if name == "" {
		name = "agentprotocol"
	}

	var stderr io.Writer
	stderr, s.stderr = agentStderr(b.Stderr)

	proc, err := acp.Spawn(ctx, acp.ProcessConfig{
		Command: b.Command,
		Args:    args,
		Dir:     cfg.WorkDir,
		Env:     b.Env,
		Stderr:  stderr,
	}, acp.ClientInfo{Name: name, Version: b.ClientVersion}, acp.Handler{
		OnUpdate:          s.onUpdate,
		OnPermission:      s.onPermission,
		OnElicitation:     s.onElicitation,
		OnExtRequest:      s.onExtRequest,
		OnExtNotification: s.onExtNotification,
		OnPeerError: func(e *acp.Error) {
			b.diagnose(fmt.Sprintf("agent reported an unattributed error: %v (code %d)", e, e.Code))
		},
		OnUnhandled: func(method string, _ json.RawMessage) {
			b.diagnose("agent called a method this client does not implement: " + method)
		},
	})
	if err != nil {
		return nil, s.stderr.quoteErr(err)
	}
	s.proc = proc
	s.stderr.flushWith(proc.FlushStderr)

	servers := mcpServersFrom(cfg.Metadata)
	if tools != nil {
		toolServer, err := b.toolServer(proc.AgentCapabilities().MCP.HTTP, tools)
		if err != nil {
			_ = proc.Kill()
			return nil, err
		}
		for _, srv := range servers {
			if srv.Name == tools.server {
				_ = proc.Kill()
				return nil, fmt.Errorf("driver: the metadata MCP server and the caller tool server are both named %q; set ACPBackend.ToolServerName", srv.Name)
			}
		}
		servers = append(servers, toolServer)
	}

	if cfg.ResumeSessionID != "" {
		proc.ReplayIdleGap = b.ReplayIdleGap
		proc.LoadTimeout = b.LoadTimeout
		res, err := proc.LoadSession(ctx, cfg.ResumeSessionID, cfg.WorkDir, servers)
		if err != nil {
			_ = proc.Kill()
			return nil, s.stderr.quoteErr(fmt.Errorf("driver: resume acp session: %w", err))
		}
		s.id = cfg.ResumeSessionID
		b.diagnose(fmt.Sprintf("resumed session %s in %s: %d update(s) replayed, %d of them conversation, %s; agent %s",
			cfg.ResumeSessionID, res.Elapsed.Round(time.Millisecond),
			res.Replayed, res.Conversation, restoredWord(res.RestoredConversation),
			answeredWord(res.Answered)))
	} else {
		sid, err := proc.NewSession(ctx, cfg.WorkDir, servers)
		if err != nil {
			_ = proc.Kill()
			return nil, s.stderr.quoteErr(fmt.Errorf("driver: open acp session: %w", err))
		}
		s.id = sid
	}

	go s.pump.run()
	s.emit(ap.NewEvent(ap.AgentEventRunStarted, s.runID, s.chatID, ap.RunStartedPayload{}))
	if s.ext != nil {
		if w := s.ext.ContextWindow(proc.InitializeRaw(), proc.SessionRaw()); w > 0 {
			s.window = w
			// A new session's context is empty; a resumed one's fill comes
			// with its replay.
			if cfg.ResumeSessionID == "" {
				s.emit(ap.NewEvent(ap.AgentEventContextUpdated, s.runID, s.chatID, ap.ContextUpdatedPayload{MaxTokens: w}))
			}
		}
	}
	go s.watch()
	return s, nil
}

// pendingRequest is one unanswered request from the agent: a permission, a
// question, an elicitation. The agent's request is parked on a channel until
// a human decides, which is what makes an approval on our side able to
// answer a prompt on someone's laptop.
type pendingRequest struct {
	toolName string
	answer   chan acpAnswer
	once     sync.Once
}

// acpAnswer is what a parked request got: a resolution, or cancelled when
// the session ended or the agent withdrew it first.
type acpAnswer struct {
	res       Resolution
	cancelled bool
}

func (p *pendingRequest) settle(a acpAnswer) { p.once.Do(func() { p.answer <- a }) }

type acpSession struct {
	proc   *acp.Process
	id     string
	runID  string
	chatID string

	// autoAllow answers every permission request with allow: the session
	// skips approvals and the agent has no flag of its own for it.
	autoAllow bool

	// images is ACPBackend.Images: images go as image blocks to an agent
	// that also declares promptCapabilities.image.
	images bool

	// tools serves SessionConfig.Tools; nil when the session has none.
	tools *acpCallerTools

	pump       *eventPump
	closeOnce  sync.Once
	emitReplay bool
	// stderr is the last of the agent's stderr, for error messages.
	stderr *tailBuffer

	// firstEvent is the resolved FirstEventTimeout; <= 0 means unbounded.
	firstEvent time.Duration
	diagnose   func(string)

	// ext adapts the agent's vendor extensions; nil for an agent without.
	ext ACPExtension
	// window is the model's context window as the extension read it from the
	// session's results, 0 when unknown: the size of a usage update that
	// leaves it out.
	window int
	// agentTurn is the id of a turn the agent started on its own, "" when
	// none is open (ACPHost.BeginAgentTurn).
	agentTurn string

	mu      sync.Mutex
	pending map[string]*pendingRequest
	// turns counts prompts still waiting on the agent's answer.
	turns int
	// waiting holds a channel per prompt that has not yet seen a sign of
	// work; alive closes and removes them all. A prompt still in it when
	// its answer arrives ended without doing anything visible.
	waiting map[chan struct{}]struct{}
}

func (s *acpSession) ID() string { return s.id }

// Call sends a request of the agent's own, such as an extension method.
func (s *acpSession) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return s.proc.Call(ctx, method, params)
}

func (s *acpSession) Events() <-chan ap.AgentEvent { return s.pump.out }

func (s *acpSession) Prompt(ctx context.Context, in Input) error {
	select {
	case <-s.proc.Done():
		return errors.New("driver: acp session has ended")
	default:
	}
	life := make(chan struct{})
	s.mu.Lock()
	s.turns++
	s.waiting[life] = struct{}{}
	s.mu.Unlock()
	s.emit(ap.NewEvent(ap.AgentEventTurnStarted, s.runID, s.chatID, ap.TurnStartedPayload{}))

	// settle lets exactly one of the prompt's answer and the first-event
	// timeout report the turn.
	var settled atomic.Bool
	settle := func() bool { return settled.CompareAndSwap(false, true) }

	go func() {
		res, err := s.proc.PromptBlocks(context.WithoutCancel(ctx), promptBlocks(in, s.images && s.proc.AgentCapabilities().Prompt.Image))
		silent := s.release(life)
		if err != nil {
			wait := time.Duration(0)
			if acp.IsStreamEnded(err) {
				// The call fails as the stream ends, a moment before the
				// process is seen to be done; without the wait a killed
				// agent's turn was reported as a plain error rather than
				// process_exited.
				wait = acpStreamEndGrace
			}
			select {
			case <-s.proc.Done():
				// The stream is gone: the agent died or the session is
				// closing. Whoever ends the session reports the turn, so
				// it is left open for them to see.
				return
			case <-time.After(wait):
			}
		}
		if !settle() {
			return // already reported as no_response
		}
		// A request still parked when the last turn ends belonged to it: the
		// agent abandoned it on cancel or finished without it. Claim it here,
		// before the turn's end, so the agent gets its cancelled response and the
		// caller is not left with an approval that can never be answered. pending
		// is not keyed by turn, so the claim happens only with no other turn in
		// flight, and the turn count and the claim share one lock so a turn
		// starting concurrently cannot have its approval swept.
		s.mu.Lock()
		s.turns--
		if s.turns == 0 {
			s.cancelParkedLocked("turn ended")
		}
		s.mu.Unlock()
		if err != nil {
			s.emit(ap.NewEvent(ap.AgentEventError, s.runID, s.chatID, ap.ErrorPayload{
				Message: err.Error(),
			}))
			return
		}
		if silent {
			// hermes before 0.18.0 ends a turn whose model call failed this
			// way, with the provider's error on stderr only.
			s.diagnose(s.stderr.quote(fmt.Sprintf("turn ended (%s) with no message, thought, tool call or plan from the agent", stopReason(res))))
		}
		s.emit(ap.NewEvent(ap.AgentEventTurnCompleted, s.runID, s.chatID, ap.TurnCompletedPayload{}))
	}()
	if s.firstEvent > 0 {
		go s.awaitFirstEvent(life, settle)
	}
	return nil
}

// promptBlocks converts our input to ACP content: the text, then an image
// block for each image with local bytes when images is set. Every other file
// is named in the text by its local path, as the other drivers do, for the
// agent to open itself. images takes both the agent's
// promptCapabilities.image and the registry's measurement: kilo declares
// image and drops the block (kilo 7.8.8), and a dropped image is worse than
// a path.
//
// A file does not go as a resource_link: the ACP baseline has every agent
// accept one, and grok 1.0.62 accepts it and leaves it out of the model's
// request, so the model is never told the file exists.
func promptBlocks(in Input, images bool) []acp.ContentBlock {
	var named []ap.FileRef
	var blocks []acp.ContentBlock
	for _, f := range in.Files {
		if img, ok := imageOf(f); ok && images {
			blocks = append(blocks, acp.ImageBlock(img.Data, img.MimeType, f.URI))
			continue
		}
		named = append(named, f)
	}
	return append([]acp.ContentBlock{acp.TextBlock(withFiles(in.Text, named))}, blocks...)
}

// awaitFirstEvent fails the turn when the agent shows no sign of work within
// firstEvent of the prompt.
func (s *acpSession) awaitFirstEvent(life chan struct{}, settle func() bool) {
	timer := time.NewTimer(s.firstEvent)
	defer timer.Stop()
	select {
	case <-life:
		return
	case <-s.proc.Done():
		return
	case <-timer.C:
	}
	s.mu.Lock()
	_, still := s.waiting[life]
	delete(s.waiting, life)
	s.mu.Unlock()
	if !still || !settle() {
		return
	}
	s.mu.Lock()
	s.turns--
	if s.turns == 0 {
		s.cancelParkedLocked("no response")
	}
	s.mu.Unlock()
	_ = s.proc.Cancel(context.Background())
	msg := fmt.Sprintf("agent sent nothing for %s after session/prompt: no message, tool call, permission request or response; session/cancel sent", s.firstEvent)
	s.emit(ap.NewEvent(ap.AgentEventError, s.runID, s.chatID, ap.ErrorPayload{
		Message: s.stderr.quote(msg), Code: CodeNoResponse,
	}))
}

// acpStreamEndGrace is how long a prompt cut short by the stream ending waits
// for the session to be seen as done.
const acpStreamEndGrace = 5 * time.Second

// release ends the wait of the prompt that owns life, whose answer has
// arrived, and reports whether it had seen no sign of work until then.
func (s *acpSession) release(life chan struct{}) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.waiting[life]
	if ok {
		close(life)
		delete(s.waiting, life)
	}
	return ok
}

// stopReason reads session/prompt's stopReason, "no stopReason" when the
// result has none.
func stopReason(res json.RawMessage) string {
	var r struct {
		StopReason string `json:"stopReason"`
	}
	if json.Unmarshal(res, &r) != nil || r.StopReason == "" {
		return "no stopReason"
	}
	return "stopReason " + r.StopReason
}

// alive records a sign of work from the agent, releasing every prompt still
// waiting for its first one.
func (s *acpSession) alive() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.waiting {
		close(ch)
		delete(s.waiting, ch)
	}
}

// isWork reports whether an update shows the agent working on a prompt, as
// opposed to describing the session (commands, mode, usage, config) or
// echoing what the user said, which agents send without the model having
// started.
func isWork(u acp.SessionUpdate) bool {
	if acp.IsUserTurn(u) {
		return false
	}
	return acp.IsConversation(u) || u.Kind == acp.UpdateKindPlan || acp.IsTurnDone(u)
}

// Interrupt sends session/cancel, then answers every parked request with
// cancelled, as ACP asks of the client: an agent may wait for those answers
// before it ends the turn, so leaving them to the turn-end sweep could hang.
func (s *acpSession) Interrupt(ctx context.Context) error {
	err := s.proc.Cancel(ctx)
	s.mu.Lock()
	if s.turns > 0 {
		s.cancelParkedLocked("interrupted")
	}
	s.mu.Unlock()
	return err
}

// Resolve answers a parked permission request.
//
// It reports an error for an unknown request rather than ignoring it: a caller
// that has lost track of which requests are outstanding would otherwise wait
// for a turn that can never finish.
func (s *acpSession) Resolve(ctx context.Context, requestID string, res Resolution) error {
	s.mu.Lock()
	p, ok := s.pending[requestID]
	if ok {
		delete(s.pending, requestID)
		p.settle(acpAnswer{res: res})
		// Emit under the lock, as the turn-end sweep does, so a request parking
		// with this same id cannot emit a new ApprovalRequired before this
		// resolution is out.
		s.emit(ap.NewEvent(ap.AgentEventApprovalResolved, s.runID, s.chatID, ap.ApprovalResolvedPayload{
			ToolInvocationID: requestID,
			ToolName:         p.toolName,
			Decision:         string(res.Decision),
			Reason:           res.Reason,
		}))
	}
	s.mu.Unlock()

	if !ok {
		return fmt.Errorf("driver: no pending request %q", requestID)
	}
	return nil
}

// Close ends the session and waits for the agent to exit. Events not yet
// read are discarded and the channel closes. After Kill it releases the
// events Kill left queued.
func (s *acpSession) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.failPending()
		err = s.proc.Wait()
		s.tools.close()
	})
	s.pump.stopNow()
	return err
}

// Kill implements Killer. The agent gets no session/close and no grace; any
// request parked on a person is cancelled. The session then ends as it does
// when the agent crashes: a turn still running reports process_exited, and
// Events closes once the queued events are read. After Close it does nothing.
func (s *acpSession) Kill() error {
	var err error
	s.closeOnce.Do(func() {
		s.failPending()
		err = s.proc.Kill()
		s.tools.close()
		s.reportExit()
		s.pump.end()
	})
	return err
}

// watch ends the session when the agent's stream ends without Close or Kill
// having asked for it: the agent crashed, was killed from outside, or quit.
// Without this a dead agent would look alive, with Events open forever.
func (s *acpSession) watch() {
	<-s.proc.Done()
	s.closeOnce.Do(func() {
		s.failPending()
		_ = s.proc.Kill() // reaps it; ExitState is then its own exit
		s.tools.close()
		s.reportExit()
		s.pump.end()
	})
}

// reportExit tells the caller a turn died with the agent. An idle agent that
// exits is reported only by Events closing, as with the other backends.
func (s *acpSession) reportExit() {
	s.mu.Lock()
	open := s.turns > 0
	s.turns = 0
	s.mu.Unlock()
	if !open {
		return
	}
	msg := "agent exited before the turn finished"
	if st := s.proc.ExitState(); st != nil {
		msg += ": " + st.String()
	}
	msg = s.stderr.quote(msg)
	s.emit(ap.NewEvent(ap.AgentEventError, s.runID, s.chatID, ap.ErrorPayload{Message: msg, Code: "process_exited"}))
}

var _ Killer = (*acpSession)(nil)

// failPending releases every parked request so the agent is not left waiting
// on a decision that will never arrive.
func (s *acpSession) failPending() {
	s.mu.Lock()
	pending := s.pending
	s.pending = map[string]*pendingRequest{}
	s.mu.Unlock()
	for _, p := range pending {
		p.settle(acpAnswer{cancelled: true})
	}
}

// cancelParkedLocked cancels every parked request when a turn ends: it settles
// each (so onPermission returns the cancelled response ACP expects) and emits
// the resolution that lets a caller close the approval. The caller holds s.mu,
// and the settle and emit happen before it is released, so a request parking
// with a reused id (the session fallback in particular) cannot emit a new
// ApprovalRequired before the old request's ApprovalResolved is out.
func (s *acpSession) cancelParkedLocked(reason string) {
	for id, p := range s.pending {
		delete(s.pending, id)
		p.settle(acpAnswer{cancelled: true})
		s.emit(ap.NewEvent(ap.AgentEventApprovalResolved, s.runID, s.chatID, ap.ApprovalResolvedPayload{
			ToolInvocationID: id,
			ToolName:         p.toolName,
			Decision:         "cancelled",
			Reason:           reason,
		}))
	}
}

func (s *acpSession) onUpdate(n acp.UpdateNotification) {
	// The window's fill is the session's state, not part of its history,
	// so it counts during a replay too: it is the fill the resume starts
	// from.
	if u, ok := n.Update.Usage(); ok {
		c := acpusage.Context(u)
		if c.MaxTokens == 0 {
			c.MaxTokens = s.window
		}
		s.emit(ap.NewEvent(ap.AgentEventContextUpdated, s.runID, s.chatID, c))
		return
	}
	if n.Replay && !s.emitReplay {
		// History from a resumed session, not progress. Emitting it would
		// announce last week's tool calls as if they were running now, which
		// is wrong in every display and wrong again in anything that counts
		// tool use. The updates are still delivered to a caller that asks for
		// them by setting EmitReplay.
		return
	}
	if !n.Replay && s.ext != nil {
		s.ext.Update(acpHost{s}, n)
	}
	if !n.Replay && isWork(n.Update) {
		s.alive()
	}
	u := n.Update
	if u.Kind == acp.UpdateKindToolCall || u.Kind == acp.UpdateKindToolCallUpdate {
		if bare, ok := s.tools.observe(u); ok {
			u.Title = bare
		}
	}
	if ev, ok := acp.EventForUpdate(u, s.runID, s.chatID); ok {
		s.emit(ev)
	}
}

// restoredWord reports whether the replay proved anything. An agent that
// accepts the load and sends only its usual session openers has given us no
// evidence it found the session at all, and that is worth saying out loud
// rather than reporting a resume that may be a blank slate.
func restoredWord(restored bool) string {
	if restored {
		return "history restored"
	}
	return "NO user turn replayed, so the history is unproven"
}

func answeredWord(answered bool) string {
	if answered {
		return "answered the call"
	}
	return "replayed and went quiet without answering"
}

// onPermission raises the agent's question as an approval-required event and
// blocks until Resolve answers it, the context ends, or the session closes.
//
// Blocking here is the point. The ACP request stays open on the agent's side
// for as long as this call takes, which is what lets a human on a different
// machine decide whether a tool runs.
func (s *acpSession) onPermission(ctx context.Context, req acp.PermissionRequest) (acp.PermissionResponse, error) {
	if !req.DuringLoad {
		s.alive()
	}
	if s.autoAllow || s.tools.owns(req) {
		// A caller tool raises no approval: the caller decides in CallTool.
		return acp.ResponseForResolution(req, ap.InterruptResolutionAllow), nil
	}
	// A permission raised with no turn in flight is orphaned and cancelled,
	// unless it came in during a load, which runs outside a turn.
	a := s.park(ctx, acp.ApprovalForPermission(req), !req.DuringLoad)
	if a.cancelled {
		return acp.Cancelled(), nil
	}
	response := acp.ResponseForResolution(req, a.res.Decision)
	if a.res.Decision == ap.InterruptResolutionAllow && a.res.Scope != ScopeOnce {
		if id, found := req.PickOption(acp.OptionKindAllowAlways, acp.OptionKindAllowOnce); found {
			response = acp.Selected(id)
		}
	}
	return response, nil
}

// park raises payload as an approval-required event and waits for Resolve,
// the context's end or the session's. A payload without a tool call id is
// addressed to the session: some agents omit one, and one unanswered
// question at a time is better than a question nobody can answer.
func (s *acpSession) park(ctx context.Context, payload ap.ApprovalRequiredPayload, cancelWhenNoTurn bool) acpAnswer {
	id := payload.ToolInvocationID
	if id == "" {
		id = s.id
	}

	p := &pendingRequest{toolName: payload.ToolName, answer: make(chan acpAnswer, 1)}

	s.mu.Lock()
	if cancelWhenNoTurn && s.turns == 0 {
		// An agent permission arriving with no turn in flight belonged to a turn
		// that already ended, so the answer is cancellation. Nothing is emitted,
		// so there is no ApprovalRequired left without its resolution. Only a
		// turn-bound request is cancelled this way: a load-time or out-of-turn
		// request has no turn to wait for and is answered or torn down instead.
		s.mu.Unlock()
		return acpAnswer{cancelled: true}
	}
	// Keep ids distinct: a reused tool-call id or the session fallback would
	// otherwise overwrite an earlier request and strand it.
	base := id
	for n := 1; ; n++ {
		if _, taken := s.pending[id]; !taken {
			break
		}
		id = fmt.Sprintf("%s#%d", base, n)
	}
	payload.ToolInvocationID = id
	s.pending[id] = p
	// Emit under the lock so a turn ending now cannot claim this request and
	// emit its resolution before the required event it pairs with.
	s.emit(ap.NewEvent(ap.AgentEventApprovalRequired, s.runID, s.chatID, payload))
	s.mu.Unlock()

	select {
	case a := <-p.answer:
		return a
	case <-ctx.Done():
	case <-s.proc.Done():
	}
	s.dropPending(id, p)
	return acpAnswer{cancelled: true}
}

// ask puts questions to the person as a form (ap.InputForm) and waits for
// the answer. A session that skips approvals still asks: nobody else can
// answer a question.
func (s *acpSession) ask(ctx context.Context, toolCallID, toolName string, args ap.StringEncodedMap, input ap.InputForm) (Resolution, bool) {
	s.alive()
	a := s.park(ctx, ap.ApprovalRequiredPayload{
		ToolInvocationID: toolCallID,
		ToolName:         toolName,
		Arguments:        args,
		Reason:           ap.InterruptReasonInput,
		Input:            &input,
	}, false)
	return a.res, !a.cancelled
}

// onElicitation asks the person what the agent's elicitation/create asks,
// as the form it already is.
func (s *acpSession) onElicitation(ctx context.Context, p acp.ElicitationParams) (acp.ElicitationResponse, error) {
	res, answered := s.ask(ctx, "", "elicitation", nil, ap.InputForm{Message: p.Message, Schema: p.Schema})
	switch {
	case !answered:
		return acp.ElicitationResponse{Action: acp.ElicitationCancel}, nil
	case res.Decision != ap.InterruptResolutionAllow:
		return acp.ElicitationResponse{Action: acp.ElicitationDecline}, nil
	}
	content, err := json.Marshal(res.Values)
	if err != nil {
		return acp.ElicitationResponse{Action: acp.ElicitationCancel}, nil
	}
	return acp.ElicitationResponse{Action: acp.ElicitationConfirm, Content: content}, nil
}

// dropPending removes a request that ended on its own context or the process,
// but only if it is still the one registered under id: a later request can
// reuse the id (the session fallback in particular), and deleting by id alone
// would drop that newcomer instead.
func (s *acpSession) dropPending(id string, p *pendingRequest) {
	s.mu.Lock()
	if cur, ok := s.pending[id]; ok && cur == p {
		delete(s.pending, id)
	}
	s.mu.Unlock()
}

func (s *acpSession) emit(ev ap.AgentEvent) { s.pump.push(ev) }

// mcpServersFrom reads MCP server declarations out of session metadata. This
// is how a caller injects its own tools into an agent it does not own: the
// agent connects to the server and the tools appear alongside its native ones.
func mcpServersFrom(md map[string]string) []acp.MCPServer {
	url := md["mcp_url"]
	if url == "" {
		return nil
	}
	server := acp.MCPServer{Name: md["mcp_name"], URL: url}
	if server.Name == "" {
		server.Name = "host"
	}
	if token := md["mcp_token"]; token != "" {
		server.Headers = map[string]string{"Authorization": "Bearer " + token}
	}
	return []acp.MCPServer{server}
}
