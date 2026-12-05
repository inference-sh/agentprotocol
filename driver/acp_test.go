package driver_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/inference-sh/agentprotocol/driver"
	"github.com/inference-sh/agentprotocol/mcpbridge"
	ap "github.com/inference-sh/agentprotocol/model"
	"github.com/inference-sh/agentprotocol/protocol/acp"
)

// The backend spawns a real process, so the tests need a real ACP agent. This
// test binary doubles as one: when the environment variable is set, TestMain
// hands control to a scripted agent instead of running tests. It is the
// standard Go trick for testing subprocess behaviour without shipping a second
// binary or depending on a coding agent being installed.

const agentEnv = "AGENTPROTOCOL_FAKE_AGENT"

// ignoreEOFEnv makes every fake ignore the end of its input and keep running,
// as a wedged agent would, so only a kill can end it.
const ignoreEOFEnv = "AGENTPROTOCOL_FAKE_IGNORE_EOF"

// lingerIfAsked is where a fake goes when its input ends.
func lingerIfAsked() {
	if os.Getenv(ignoreEOFEnv) != "" {
		time.Sleep(time.Hour)
	}
}

func TestMain(m *testing.M) {
	// Launched as the stdio MCP bridge of an agent (StdioBridge).
	mcpbridge.Main()
	if script := os.Getenv(agentEnv); script != "" {
		runFakeAgent(script)
		return
	}
	os.Exit(m.Run())
}

// backendRunning returns a backend that launches this test binary as an agent
// following the named script.
func backendRunning(t *testing.T, script string) *driver.ACPBackend {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("locate test binary: %v", err)
	}
	return &driver.ACPBackend{
		Command:       exe,
		Env:           append(os.Environ(), agentEnv+"="+script),
		ClientName:    "driver-test",
		ClientVersion: "1",
	}
}

// collect drains events until the channel closes or the deadline passes.
func collect(t *testing.T, ch <-chan ap.AgentEvent, want int, timeout time.Duration) []ap.AgentEvent {
	t.Helper()
	var got []ap.AgentEvent
	deadline := time.After(timeout)
	for len(got) < want {
		select {
		case ev, ok := <-ch:
			if !ok {
				return got
			}
			got = append(got, ev)
		case <-deadline:
			return got
		}
	}
	return got
}

func typesOf(events []ap.AgentEvent) []ap.AgentEventType {
	out := make([]ap.AgentEventType, len(events))
	for i, e := range events {
		out[i] = e.Type
	}
	return out
}

func findEvent(events []ap.AgentEvent, want ap.AgentEventType) (ap.AgentEvent, bool) {
	for _, e := range events {
		if e.Type == want {
			return e, true
		}
	}
	return ap.AgentEvent{}, false
}

func TestOpenStartsASessionAndReportsIt(t *testing.T) {
	b := backendRunning(t, "echo")

	sess, err := b.Open(context.Background(), driver.SessionConfig{
		RunID:   "run_1",
		ChatID:  "chat_1",
		WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()

	if sess.ID() != "sess_fake" {
		t.Errorf("session ID = %q, want the one the agent assigned", sess.ID())
	}

	events := collect(t, sess.Events(), 1, 2*time.Second)
	if len(events) == 0 {
		t.Fatal("opening a session emitted no events")
	}
	if events[0].Type != ap.AgentEventRunStarted {
		t.Errorf("first event = %s, want run started", events[0].Type)
	}
	if events[0].RunID != "run_1" || events[0].ChatID != "chat_1" {
		t.Errorf("event not stamped with our identifiers: run=%q chat=%q",
			events[0].RunID, events[0].ChatID)
	}
}

func TestPromptStreamsContentAndCompletesTheTurn(t *testing.T) {
	b := backendRunning(t, "echo")

	sess, err := b.Open(context.Background(), driver.SessionConfig{
		RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()

	if err := sess.Prompt(context.Background(), driver.TextInput("hello")); err != nil {
		t.Fatalf("prompt: %v", err)
	}

	events := collect(t, sess.Events(), 4, 3*time.Second)
	types := typesOf(events)
	t.Logf("events: %v", types)

	if _, ok := findEvent(events, ap.AgentEventContentDelta); !ok {
		t.Error("no content delta; the agent's output never reached the caller")
	}
	if _, ok := findEvent(events, ap.AgentEventTurnCompleted); !ok {
		t.Error("no turn completed; a caller cannot tell the work finished")
	}

	delta, _ := findEvent(events, ap.AgentEventContentDelta)
	payload, ok := ap.PayloadAs[ap.ContentDeltaPayload](delta, ap.AgentEventContentDelta)
	if !ok {
		t.Fatal("content delta carried no decodable payload")
	}
	if payload.Delta != "you said hello" {
		t.Errorf("delta = %q, want the agent's reply", payload.Delta)
	}
}

func TestPromptNamesFilesInTheText(t *testing.T) {
	b := backendRunning(t, "attachments")
	sess, err := b.Open(context.Background(), driver.SessionConfig{RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir()})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()

	in := driver.Input{Text: "look", Files: []ap.FileRef{
		{URI: "file:///tmp/a.png", Filename: "a.png", ContentType: "image/png"},
		{URI: "https://example.com/b.txt"},
	}}
	if err := sess.Prompt(context.Background(), in); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	delta, ok := findEvent(collect(t, sess.Events(), 4, 3*time.Second), ap.AgentEventContentDelta)
	if !ok {
		t.Fatal("no reply")
	}
	payload, _ := ap.PayloadAs[ap.ContentDeltaPayload](delta, ap.AgentEventContentDelta)
	want := "look\n\nAttached files:\n- a.png (/tmp/a.png)\n- https://example.com/b.txt"
	if payload.Delta != want {
		t.Errorf("agent saw %q, want %q", payload.Delta, want)
	}
}

func TestPermissionBecomesAnApprovalEventAndResolveAnswersIt(t *testing.T) {
	// This is the whole point of the backend: a question asked by a process on
	// one machine becomes an event a human can answer from somewhere else.
	b := backendRunning(t, "permission")

	sess, err := b.Open(context.Background(), driver.SessionConfig{
		RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()

	if err := sess.Prompt(context.Background(), driver.TextInput("do something risky")); err != nil {
		t.Fatalf("prompt: %v", err)
	}

	events := collect(t, sess.Events(), 3, 3*time.Second)
	approval, ok := findEvent(events, ap.AgentEventApprovalRequired)
	if !ok {
		t.Fatalf("no approval event; got %v", typesOf(events))
	}

	payload, ok := ap.PayloadAs[ap.ApprovalRequiredPayload](approval, ap.AgentEventApprovalRequired)
	if !ok {
		t.Fatal("approval event carried no decodable payload")
	}
	if payload.ToolName != "dangerous" {
		t.Errorf("tool name = %q, want the tool awaiting approval", payload.ToolName)
	}
	if payload.ToolInvocationID == "" {
		t.Fatal("approval carried no invocation ID, so nothing can be answered")
	}

	if err := sess.Resolve(context.Background(), payload.ToolInvocationID, driver.Allow()); err != nil {
		t.Fatalf("resolve: %v", err)
	}

	rest := collect(t, sess.Events(), 3, 3*time.Second)
	all := append(events, rest...)
	if _, ok := findEvent(all, ap.AgentEventApprovalResolved); !ok {
		t.Error("no approval-resolved event after answering")
	}
	if _, ok := findEvent(all, ap.AgentEventTurnCompleted); !ok {
		t.Errorf("turn never completed after approval; got %v", typesOf(all))
	}
}

func TestInterruptCancelsAParkedApproval(t *testing.T) {
	// An approval parked on a human must not outlive the turn it belongs to. On
	// interrupt the agent abandons its open permission request and ends the
	// turn; the driver must cancel that request, so the agent receives its
	// cancelled response and the onPermission goroutine returns, and must tell
	// the caller the approval was cancelled, rather than leaving it dangling
	// until the session is torn down. Two agents: one ends the turn on cancel
	// alone, one waits for the cancelled answer first, which only an interrupt
	// that answers parked requests itself can give.
	for _, script := range []string{"permission-cancel", "permission-cancel-wait"} {
		t.Run(script, func(t *testing.T) { interruptCancelsAParkedApproval(t, script) })
	}
}

func interruptCancelsAParkedApproval(t *testing.T, script string) {
	b := backendRunning(t, script)
	sess, err := b.Open(context.Background(), driver.SessionConfig{
		RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()

	if err := sess.Prompt(context.Background(), driver.TextInput("do something risky")); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	approval, ok := findEvent(collect(t, sess.Events(), 3, 3*time.Second), ap.AgentEventApprovalRequired)
	if !ok {
		t.Fatal("agent never parked on an approval")
	}
	parked, _ := ap.PayloadAs[ap.ApprovalRequiredPayload](approval, ap.AgentEventApprovalRequired)

	if err := sess.Interrupt(context.Background()); err != nil {
		t.Fatalf("interrupt: %v", err)
	}

	// The turn ends, and the parked approval is resolved as cancelled before it.
	// Before the fix the resolution never arrived: the request stayed parked on
	// a context that never cancels.
	after := until(t, sess.Events(), ap.AgentEventTurnCompleted)
	resolved, ok := findEvent(after, ap.AgentEventApprovalResolved)
	if !ok {
		t.Fatalf("interrupt left the approval dangling; got %v", typesOf(after))
	}
	rp, _ := ap.PayloadAs[ap.ApprovalResolvedPayload](resolved, ap.AgentEventApprovalResolved)
	if rp.ToolInvocationID != parked.ToolInvocationID {
		t.Errorf("resolved %q, want the parked request %q", rp.ToolInvocationID, parked.ToolInvocationID)
	}
	if rp.Decision != "cancelled" {
		t.Errorf("decision = %q, want cancelled", rp.Decision)
	}

	// The request is gone, so resolving it now fails: no goroutine is still
	// parked on it.
	if err := sess.Resolve(context.Background(), parked.ToolInvocationID, driver.Allow()); err == nil {
		t.Error("the cancelled approval was still resolvable, so it was never released")
	}

	// The cancel must reach the agent over the wire, not only the event stream:
	// the fake agent echoes the outcome it received on the permission response,
	// and that echo must name a cancellation. It is a content delta that can
	// arrive just before or after the turn completes, so check what was already
	// collected, then read on until it appears.
	const wantWire = "wire-outcome:cancelled"
	hasWire := func(events []ap.AgentEvent) bool {
		for _, ev := range events {
			if p, ok := ap.PayloadAs[ap.ContentDeltaPayload](ev, ap.AgentEventContentDelta); ok && strings.Contains(p.Delta, wantWire) {
				return true
			}
		}
		return false
	}
	if !hasWire(after) && !hasWire(until(t, sess.Events(), ap.AgentEventContentDelta)) {
		t.Error("the agent never received the cancelled permission response over the wire")
	}
}

func TestTwoApprovalsSharingAToolCallIDStayDistinct(t *testing.T) {
	// Two permission requests can carry the same tool-call id (or none, so both
	// fall back to the session id). Parked at once they must stay distinct
	// approvals: one must not overwrite the other in the pending map, and each
	// must be answerable on its own.
	b := backendRunning(t, "permission-collision")
	sess, err := b.Open(context.Background(), driver.SessionConfig{
		RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()

	if err := sess.Prompt(context.Background(), driver.TextInput("do two risky things")); err != nil {
		t.Fatalf("prompt: %v", err)
	}

	// Both approvals arrive; their invocation ids must differ.
	var ids []string
	deadline := time.After(3 * time.Second)
	for len(ids) < 2 {
		select {
		case ev := <-sess.Events():
			if p, ok := ap.PayloadAs[ap.ApprovalRequiredPayload](ev, ap.AgentEventApprovalRequired); ok {
				ids = append(ids, p.ToolInvocationID)
			}
		case <-deadline:
			t.Fatalf("got %d approval-required events, want 2: %v", len(ids), ids)
		}
	}
	if ids[0] == ids[1] {
		t.Fatalf("both approvals carry id %q, so one overwrote the other", ids[0])
	}

	// Each resolves on its own id; neither answer reports an unknown request.
	for _, id := range ids {
		if err := sess.Resolve(context.Background(), id, driver.Allow()); err != nil {
			t.Fatalf("resolve %q: %v", id, err)
		}
	}

	resolved := map[string]bool{}
	for _, ev := range until(t, sess.Events(), ap.AgentEventTurnCompleted) {
		if p, ok := ap.PayloadAs[ap.ApprovalResolvedPayload](ev, ap.AgentEventApprovalResolved); ok {
			resolved[p.ToolInvocationID] = true
		}
	}
	for _, id := range ids {
		if !resolved[id] {
			t.Errorf("approval %q never resolved; the collision lost it", id)
		}
	}
}

// fakeAutoApproveFlag stands in for an agent's own skip-permissions flag.
const fakeAutoApproveFlag = "--fake-yolo"

func TestSkipApprovalsPassesTheAgentsOwnFlag(t *testing.T) {
	b := backendRunning(t, "permission")
	b.AutoApproveArgs = []string{fakeAutoApproveFlag}
	sess, err := b.Open(context.Background(), driver.SessionConfig{WorkDir: t.TempDir(), Approvals: driver.ApprovalsSkip})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()
	_ = sess.Prompt(context.Background(), driver.TextInput("do something risky"))
	events := until(t, sess.Events(), ap.AgentEventTurnCompleted)
	if _, ok := findEvent(events, ap.AgentEventApprovalRequired); ok {
		t.Error("asked for approval in a session that skips them")
	}
	if got := textOf(events); got != "ran unasked" {
		t.Errorf("text = %q, want the agent launched with its skip flag", got)
	}
}

func TestSkipApprovalsAllowsForAnAgentWithoutAFlag(t *testing.T) {
	sess, err := backendRunning(t, "permission").Open(context.Background(),
		driver.SessionConfig{WorkDir: t.TempDir(), Approvals: driver.ApprovalsSkip})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()
	_ = sess.Prompt(context.Background(), driver.TextInput("do something risky"))
	events := until(t, sess.Events(), ap.AgentEventTurnCompleted)
	if _, ok := findEvent(events, ap.AgentEventApprovalRequired); ok {
		t.Error("asked for approval in a session that skips them")
	}
	if got := textOf(events); got != "done o_allow" {
		t.Errorf("text = %q, want the request allowed once", got)
	}
}

func TestAutoApproveArgsUnusedWhenAsking(t *testing.T) {
	b := backendRunning(t, "permission")
	b.AutoApproveArgs = []string{fakeAutoApproveFlag}
	sess, err := b.Open(context.Background(), driver.SessionConfig{WorkDir: t.TempDir()})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()
	_ = sess.Prompt(context.Background(), driver.TextInput("do something risky"))
	if _, ok := findEvent(collect(t, sess.Events(), 3, 3*time.Second), ap.AgentEventApprovalRequired); !ok {
		t.Error("the agent's skip flag reached a session that asks")
	}
}

func TestResolveUnknownRequestIsAnError(t *testing.T) {
	// Silently ignoring it would leave the caller waiting for a turn that can
	// never finish.
	b := backendRunning(t, "echo")
	sess, err := b.Open(context.Background(), driver.SessionConfig{
		RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()

	if err := sess.Resolve(context.Background(), "never_asked", driver.Allow()); err == nil {
		t.Error("resolving an unknown request succeeded")
	}
}

func TestCloseEndsTheEventStream(t *testing.T) {
	b := backendRunning(t, "echo")
	sess, err := b.Open(context.Background(), driver.SessionConfig{
		RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	_ = sess.Close()

	select {
	case _, open := <-drain(sess.Events()):
		if open {
			t.Error("event channel still open after close")
		}
	case <-time.After(2 * time.Second):
		t.Error("event channel never closed; a consumer would block forever")
	}
}

// killMidWork kills a session whose agent is in the middle of a turn and
// would ignore the end of its input. Kill must not wait out a shutdown grace,
// Events must close, and a second Kill and a Close must be harmless. It
// returns the events that arrived after the kill.
func killMidWork(t *testing.T, sess driver.Session) []ap.AgentEvent {
	t.Helper()
	k, ok := sess.(driver.Killer)
	if !ok {
		t.Fatalf("%T does not implement driver.Killer", sess)
	}
	start := time.Now()
	if err := k.Kill(); err != nil {
		t.Fatalf("kill: %v", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("kill took %s; it waited for a graceful shutdown", d)
	}

	var got []ap.AgentEvent
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev, ok := <-sess.Events():
			if !ok {
				if err := k.Kill(); err != nil {
					t.Errorf("second kill: %v", err)
				}
				start = time.Now()
				_ = sess.Close()
				if d := time.Since(start); d > time.Second {
					t.Errorf("close after kill took %s", d)
				}
				return got
			}
			got = append(got, ev)
		case <-deadline:
			t.Fatalf("events never closed after kill; got %v", typesOf(got))
		}
	}
}

// killAfterClose checks Kill is harmless on a session already closed.
func killAfterClose(t *testing.T, sess driver.Session) {
	t.Helper()
	if err := sess.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
	if err := sess.(driver.Killer).Kill(); err != nil {
		t.Errorf("kill after close: %v", err)
	}
	select {
	case <-drain(sess.Events()):
	case <-time.After(3 * time.Second):
		t.Error("events still open")
	}
}

func TestKillEndsAWedgedAgentAtOnce(t *testing.T) {
	b := backendRunning(t, "permission")
	b.Env = append(b.Env, ignoreEOFEnv+"=1")
	sess, err := b.Open(context.Background(), driver.SessionConfig{
		RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_ = sess.Prompt(context.Background(), driver.TextInput("do something risky"))
	approval, ok := findEvent(collect(t, sess.Events(), 3, 3*time.Second), ap.AgentEventApprovalRequired)
	if !ok {
		t.Fatal("agent never parked on an approval")
	}
	p, _ := ap.PayloadAs[ap.ApprovalRequiredPayload](approval, ap.AgentEventApprovalRequired)

	after := killMidWork(t, sess)
	if ev, ok := findEvent(after, ap.AgentEventError); !ok {
		t.Errorf("killing a session mid-turn reported no error; got %v", typesOf(after))
	} else if p, _ := ap.PayloadAs[ap.ErrorPayload](ev, ap.AgentEventError); p.Code != "process_exited" {
		t.Errorf("error code = %q, want process_exited", p.Code)
	}
	if err := sess.Resolve(context.Background(), p.ToolInvocationID, driver.Allow()); err == nil {
		t.Error("resolving a request of a killed agent succeeded")
	}
}

// untilClosed reads every event until the channel closes.
func untilClosed(t *testing.T, ch <-chan ap.AgentEvent, timeout time.Duration) []ap.AgentEvent {
	t.Helper()
	var got []ap.AgentEvent
	deadline := time.After(timeout)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return got
			}
			got = append(got, ev)
		case <-deadline:
			t.Fatalf("events never closed; the dead agent looks alive. got %v", typesOf(got))
		}
	}
}

func TestAgentDyingMidTurnEndsTheSession(t *testing.T) {
	b := backendRunning(t, "crash-mid-turn")
	sess, err := b.Open(context.Background(), driver.SessionConfig{
		RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()
	if err := sess.Prompt(context.Background(), driver.TextInput("go")); err != nil {
		t.Fatalf("prompt: %v", err)
	}

	got := untilClosed(t, sess.Events(), 5*time.Second)
	var errs []ap.ErrorPayload
	for _, ev := range got {
		if ev.Type == ap.AgentEventError {
			p, _ := ap.PayloadAs[ap.ErrorPayload](ev, ap.AgentEventError)
			errs = append(errs, p)
		}
		if ev.Type == ap.AgentEventTurnCompleted {
			t.Error("a turn the agent died in was reported completed")
		}
	}
	if len(errs) != 1 {
		t.Fatalf("got %d error events, want exactly one; events %v", len(errs), typesOf(got))
	}
	if errs[0].Code != "process_exited" {
		t.Errorf("error code = %q, want process_exited", errs[0].Code)
	}
	if !strings.Contains(errs[0].Message, "exit status 3") {
		t.Errorf("error message %q does not carry the agent's exit status", errs[0].Message)
	}
	if err := sess.Prompt(context.Background(), driver.TextInput("again")); err == nil {
		t.Error("prompting a dead agent succeeded")
	}
	if err := sess.Close(); err != nil {
		t.Errorf("close after the agent died: %v", err)
	}
}

func TestAgentExitingWhileIdleClosesEventsWithoutAnError(t *testing.T) {
	b := backendRunning(t, "exit-after-turn")
	sess, err := b.Open(context.Background(), driver.SessionConfig{
		RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()
	if err := sess.Prompt(context.Background(), driver.TextInput("go")); err != nil {
		t.Fatalf("prompt: %v", err)
	}

	got := untilClosed(t, sess.Events(), 5*time.Second)
	if _, ok := findEvent(got, ap.AgentEventTurnCompleted); !ok {
		t.Errorf("the finished turn was not reported; got %v", typesOf(got))
	}
	if ev, ok := findEvent(got, ap.AgentEventError); ok {
		t.Errorf("an idle agent exiting reported an error: %+v", ev)
	}
}

func TestKillAfterCloseIsHarmless(t *testing.T) {
	b := backendRunning(t, "echo")
	sess, err := b.Open(context.Background(), driver.SessionConfig{WorkDir: t.TempDir()})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	killAfterClose(t, sess)
}

// drain reads until the channel closes and reports the final state.
func drain(ch <-chan ap.AgentEvent) <-chan ap.AgentEvent {
	out := make(chan ap.AgentEvent)
	go func() {
		for range ch {
		}
		close(out)
	}()
	return out
}

func TestBackendDeclaresWhatItCanDo(t *testing.T) {
	b := &driver.ACPBackend{Command: "irrelevant"}
	caps := b.Capabilities()

	if b.Kind() != driver.KindACP {
		t.Errorf("kind = %q", b.Kind())
	}
	if !caps.Approvals {
		t.Error("ACP carries permission requests; approvals should be true")
	}
	// This assertion used to read the other way, on the reasoning that a
	// session lives inside a process. It does not: the agent persists the
	// session and session/load brings the conversation into a new process.
	// Every agent measured accepts the call after a clean close.
	if !caps.Resume {
		t.Error("session/load resumes a persisted session; resume should be true")
	}
}

// Resuming must not replay history as live events. A run that announced last
// week's tool calls as happening now would be wrong in every display, and in
// the api it would raise an approval for each one.
func TestResumeReplaysHistoryWithoutEmittingIt(t *testing.T) {
	for _, script := range []string{"resume", "resume-quiet"} {
		t.Run(script, func(t *testing.T) {
			var diags []string
			b := backendRunning(t, script)
			b.OnDiagnostic = func(m string) { diags = append(diags, m) }
			b.ReplayIdleGap = 200 * time.Millisecond

			sess, err := b.Open(context.Background(), driver.SessionConfig{
				RunID:           "run-1",
				WorkDir:         t.TempDir(),
				ResumeSessionID: "ses_f647af",
			})
			if err != nil {
				t.Fatalf("resume: %v", err)
			}
			defer sess.Close()

			if sess.ID() != "ses_f647af" {
				t.Errorf("session id = %q, want the one we resumed", sess.ID())
			}

			// Only run_started, never the replayed chunks.
			select {
			case ev := <-sess.Events():
				if ev.Type != ap.AgentEventRunStarted {
					t.Errorf("first event = %s, want run_started; replay leaked into the stream", ev.Type)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("no run_started event")
			}
			select {
			case ev := <-sess.Events():
				t.Errorf("unexpected event %s: replayed history was emitted", ev.Type)
			case <-time.After(300 * time.Millisecond):
			}

			if len(diags) == 0 {
				t.Error("a resume should report how much it replayed")
			}
		})
	}
}

func TestResumeCanOptIntoTheHistory(t *testing.T) {
	b := backendRunning(t, "resume")
	b.EmitReplay = true

	sess, err := b.Open(context.Background(), driver.SessionConfig{
		RunID:           "run-1",
		WorkDir:         t.TempDir(),
		ResumeSessionID: "ses_f647af",
	})
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	defer sess.Close()

	var kinds []ap.AgentEventType
	deadline := time.After(3 * time.Second)
	for len(kinds) < 3 {
		select {
		case ev := <-sess.Events():
			kinds = append(kinds, ev.Type)
		case <-deadline:
			t.Fatalf("only saw %v; want the replayed history too", kinds)
		}
	}
}

func TestOpenWithoutACommandFails(t *testing.T) {
	b := &driver.ACPBackend{}
	if _, err := b.Open(context.Background(), driver.SessionConfig{}); err == nil {
		t.Error("opened a session with no command to launch")
	}
}

// --- the fake agent ---

// runFakeAgent speaks just enough ACP to exercise the backend, following one
// of a few named scripts.
func runFakeAgent(script string) {
	if strings.HasPrefix(script, "grok-") {
		runFakeGrok(script)
		return
	}
	if script == "stdio-tools" {
		runFakeStdioTools()
		return
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 64<<10), 1<<20)
	out := os.Stdout

	send := func(v any) {
		data, _ := json.Marshal(v)
		out.Write(append(data, '\n'))
	}
	reply := func(id int, result any) {
		send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	update := func(u acp.SessionUpdate) {
		send(map[string]any{
			"jsonrpc": "2.0",
			"method":  acp.MethodSessionUpdate,
			"params":  acp.UpdateNotification{SessionID: "sess_fake", Update: u},
		})
	}

	// pendingPrompt holds the prompt call ID while we wait for a permission
	// answer, so the turn only completes after the human decides.
	pendingPrompt := 0

	// collisionAcks counts the permission answers back for "permission-collision",
	// so the turn ends only once both parked requests are resolved.
	collisionAcks := 0

	// tools is the caller tool server session/new declared, for
	// "caller-tools".
	var tools fakeToolServer

	for in.Scan() {
		var msg acp.Message
		if json.Unmarshal(in.Bytes(), &msg) != nil {
			continue
		}

		switch {
		case msg.Method == acp.MethodInitialize:
			if script == "die-on-init" {
				// A launch failure whose only explanation is on stderr.
				os.Stderr.WriteString("fatal: config.yaml: unknown provider\n")
				os.Exit(2)
			}
			if script == "caller-tools" {
				reply(*msg.ID, map[string]any{"protocolVersion": acp.ProtocolVersion,
					"agentCapabilities": map[string]any{"mcpCapabilities": map[string]any{"http": true}}})
				continue
			}
			reply(*msg.ID, map[string]any{"protocolVersion": acp.ProtocolVersion})

		case msg.Method == acp.MethodSessionNew:
			if script == "caller-tools" {
				// Keep the raw declaration, to check its wire form, and the
				// server to call.
				var p struct {
					MCPServers []json.RawMessage `json:"mcpServers"`
				}
				_ = json.Unmarshal(msg.Params, &p)
				for _, raw := range p.MCPServers {
					var srv acp.MCPServer
					_ = json.Unmarshal(raw, &srv)
					if srv.Name == "tools" {
						tools = fakeToolServer{raw: string(raw), srv: srv}
					}
				}
			}
			reply(*msg.ID, acp.NewSessionResult{SessionID: "sess_fake"})

		case msg.Method == acp.MethodSessionLoad:
			// Replay two updates, as a resuming agent does. Under the
			// "resume-quiet" script the call is never answered, which is how
			// most real agents behave.
			update(acp.SessionUpdate{
				Kind:    acp.UpdateKindAgentMessageChunk,
				Content: json.RawMessage(`{"type":"text","text":"old question"}`),
			})
			update(acp.SessionUpdate{
				Kind:    acp.UpdateKindAgentMessageChunk,
				Content: json.RawMessage(`{"type":"text","text":"old answer"}`),
			})
			if script != "resume-quiet" {
				reply(*msg.ID, map[string]any{})
			}

		case msg.Method == acp.MethodSessionPrompt:
			var p acp.PromptParams
			_ = json.Unmarshal(msg.Params, &p)
			text := ""
			if len(p.Prompt) > 0 {
				text = p.Prompt[0].Text
			}

			if script == "diagnostics" {
				// An agent-initiated call this client does not implement,
				// then a normal turn. The id-less error comes at close.
				send(map[string]any{
					"jsonrpc": "2.0", "id": 8001,
					"method": "_kiro.dev/telemetry", "params": map[string]any{},
				})
				update(acp.SessionUpdate{
					Kind:    acp.UpdateKindAgentMessageChunk,
					Content: json.RawMessage(`{"type":"text","text":"done"}`),
				})
				reply(*msg.ID, map[string]any{"stopReason": "end_turn"})
				continue
			}

			if script == "silent" {
				// Session bookkeeping, then nothing: an agent waiting on a
				// backend that never answers. It ignores session/cancel.
				os.Stderr.WriteString("waiting for backend\n")
				update(acp.SessionUpdate{Kind: acp.UpdateKindAvailableCommands})
				update(acp.SessionUpdate{
					Kind:    acp.UpdateKindUserMessageChunk,
					Content: json.RawMessage(`{"type":"text","text":"` + text + `"}`),
				})
				continue
			}

			if script == "slow-turn" {
				// The first sign of work comes late but inside the bound,
				// then the turn runs well past it.
				time.Sleep(150 * time.Millisecond)
				update(acp.SessionUpdate{
					Kind:    acp.UpdateKindAgentThoughtChunk,
					Content: json.RawMessage(`{"type":"text","text":"thinking"}`),
				})
				time.Sleep(600 * time.Millisecond)
				update(acp.SessionUpdate{
					Kind:    acp.UpdateKindAgentMessageChunk,
					Content: json.RawMessage(`{"type":"text","text":"done"}`),
				})
				reply(*msg.ID, map[string]any{"stopReason": "end_turn"})
				continue
			}

			if script == "usage" {
				// usage_update as the ACP schema has it: used and size
				// required, cost optional.
				used, size := int64(52000), int64(200000)
				update(acp.SessionUpdate{
					Kind:    acp.UpdateKindAgentMessageChunk,
					Content: json.RawMessage(`{"type":"text","text":"done"}`),
				})
				update(acp.SessionUpdate{Kind: acp.UpdateKindUsageUpdate, Used: &used, Size: &size, Cost: &acp.Cost{Amount: 0.12, Currency: "USD"}})
				reply(*msg.ID, map[string]any{"stopReason": "end_turn"})
				continue
			}

			if script == "no-work" {
				// hermes before 0.18.0 after a failed model call: the error
				// on stderr, end_turn with nothing in the turn.
				os.Stderr.WriteString("HTTP 401: User not found.\n")
				reply(*msg.ID, map[string]any{"stopReason": "end_turn"})
				continue
			}

			if script == "crash-mid-turn" {
				// Start answering, then die with the turn unfinished.
				update(acp.SessionUpdate{
					Kind:    acp.UpdateKindAgentMessageChunk,
					Content: json.RawMessage(`{"type":"text","text":"working"}`),
				})
				os.Stderr.WriteString("panic: backend went away\n")
				os.Exit(3)
			}

			if script == "exit-after-turn" {
				// Finish the turn properly, then quit while idle.
				reply(*msg.ID, map[string]any{"stopReason": "end_turn"})
				time.Sleep(100 * time.Millisecond)
				os.Exit(0)
			}

			if script == "attachments" {
				// Echo the prompt's blocks: its text, and the type and URI of
				// any other.
				var seen []string
				for _, blk := range p.Prompt {
					if blk.Type == "text" {
						seen = append(seen, blk.Text)
						continue
					}
					seen = append(seen, blk.Type+" "+blk.URI)
				}
				out, _ := json.Marshal(strings.Join(seen, "; "))
				update(acp.SessionUpdate{
					Kind:    acp.UpdateKindAgentMessageChunk,
					Content: json.RawMessage(`{"type":"text","text":` + string(out) + `}`),
				})
				reply(*msg.ID, map[string]any{"stopReason": "end_turn"})
				continue
			}

			if script == "caller-tools" {
				// What an agent does with an MCP tool: list it, announce the
				// call under its own prefixed name, ask permission, and call
				// it once allowed (on the answer to 9002, below).
				pendingPrompt = *msg.ID
				tools.list = tools.post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"fake","version":"1"}}}`) +
					" " + tools.post(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
				tools.unauth = tools.status(false)
				update(acp.SessionUpdate{
					Kind: acp.UpdateKindToolCall, ToolCallID: "call_ours", Title: "mcp__tools__echo",
					Status: "pending", RawInput: json.RawMessage(`{"text":"hi"}`),
				})
				send(map[string]any{
					"jsonrpc": "2.0", "id": 9002, "method": acp.MethodRequestPermission,
					"params": acp.PermissionRequest{
						SessionID: "sess_fake",
						ToolCall:  &acp.PermissionToolRef{ToolCallID: "call_ours", Title: "mcp__tools__echo", RawInput: json.RawMessage(`{"text":"hi"}`)},
						Options: []acp.PermissionOption{
							{OptionID: "o_allow", Kind: acp.OptionKindAllowOnce},
							{OptionID: "o_reject", Kind: acp.OptionKindRejectOnce},
						},
					},
				})
				continue
			}

			if script == "permission" && slices.Contains(os.Args, fakeAutoApproveFlag) {
				// Launched with its own skip flag: runs the tool unasked.
				update(acp.SessionUpdate{
					Kind:    acp.UpdateKindAgentMessageChunk,
					Content: json.RawMessage(`{"type":"text","text":"ran unasked"}`),
				})
				reply(*msg.ID, map[string]any{"stopReason": "end_turn"})
				continue
			}

			if script == "permission-collision" {
				// Two permission requests sharing one tool-call id, both parked
				// at once: the driver must keep them as distinct, independently
				// resolvable approvals rather than letting the second overwrite
				// the first.
				pendingPrompt = *msg.ID
				for _, id := range []int{9201, 9202} {
					send(map[string]any{
						"jsonrpc": "2.0", "id": id, "method": acp.MethodRequestPermission,
						"params": acp.PermissionRequest{
							SessionID: "sess_fake",
							ToolCall:  &acp.PermissionToolRef{ToolCallID: "call_danger", Title: "dangerous"},
							Options: []acp.PermissionOption{
								{OptionID: "o_allow", Kind: acp.OptionKindAllowOnce},
								{OptionID: "o_reject", Kind: acp.OptionKindRejectOnce},
							},
						},
					})
				}
				continue
			}

			if script == "permission" || script == "permission-cancel" || script == "permission-cancel-wait" {
				pendingPrompt = *msg.ID
				send(map[string]any{
					"jsonrpc": "2.0",
					"id":      9001,
					"method":  acp.MethodRequestPermission,
					"params": acp.PermissionRequest{
						SessionID: "sess_fake",
						ToolCall: &acp.PermissionToolRef{
							ToolCallID: "call_danger",
							Title:      "dangerous",
							RawInput:   json.RawMessage(`{"target":"prod"}`),
						},
						Options: []acp.PermissionOption{
							{OptionID: "o_allow", Kind: acp.OptionKindAllowOnce},
							{OptionID: "o_reject", Kind: acp.OptionKindRejectOnce},
						},
					},
				})
				continue
			}

			update(acp.SessionUpdate{
				Kind:    acp.UpdateKindAgentMessageChunk,
				Content: json.RawMessage(`{"type":"text","text":"you said ` + text + `"}`),
			})
			reply(*msg.ID, map[string]any{"stopReason": "end_turn"})

		case msg.IsResponse() && msg.ID != nil && *msg.ID == 9002:
			// Our tool was allowed: call it, report it done under a bare
			// update, then ask about the agent's own tool that happens to
			// share its bare name (9003).
			var res acp.PermissionResponse
			_ = json.Unmarshal(msg.Result, &res)
			out := tools.post(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hi"}}}`)
			update(acp.SessionUpdate{
				Kind: acp.UpdateKindToolCallUpdate, ToolCallID: "call_ours", Status: "completed",
				Content: json.RawMessage(`[{"type":"text","text":"tool ran"}]`),
			})
			report, _ := json.Marshal(map[string]string{
				"decl": tools.raw, "url": tools.srv.URL, "auth": tools.srv.Headers["Authorization"],
				"list": tools.list, "unauth": tools.unauth, "call": out, "option": res.Outcome.OptionID,
			})
			text, _ := json.Marshal(string(report))
			update(acp.SessionUpdate{
				Kind:    acp.UpdateKindAgentMessageChunk,
				Content: json.RawMessage(`{"type":"text","text":` + string(text) + `}`),
			})
			update(acp.SessionUpdate{Kind: acp.UpdateKindToolCall, ToolCallID: "call_builtin", Title: "echo", Status: "pending"})
			send(map[string]any{
				"jsonrpc": "2.0", "id": 9003, "method": acp.MethodRequestPermission,
				"params": acp.PermissionRequest{
					SessionID: "sess_fake",
					ToolCall:  &acp.PermissionToolRef{ToolCallID: "call_builtin", Title: "echo"},
					Options: []acp.PermissionOption{
						{OptionID: "o_allow", Kind: acp.OptionKindAllowOnce},
						{OptionID: "o_reject", Kind: acp.OptionKindRejectOnce},
					},
				},
			})

		case msg.IsResponse() && msg.ID != nil && *msg.ID == 9003:
			update(acp.SessionUpdate{Kind: acp.UpdateKindToolCallUpdate, ToolCallID: "call_builtin", Status: "failed"})
			reply(pendingPrompt, map[string]any{"stopReason": "end_turn"})

		case msg.IsResponse() && msg.ID != nil && (*msg.ID == 9201 || *msg.ID == 9202):
			// A collision approval was answered; finish the turn once both are.
			collisionAcks++
			if collisionAcks == 2 && pendingPrompt != 0 {
				reply(pendingPrompt, map[string]any{"stopReason": "end_turn"})
			}

		case msg.IsResponse() && msg.ID != nil && *msg.ID == 9001:
			if script == "permission-cancel" || script == "permission-cancel-wait" {
				// The driver cancelled the open request. Echo the outcome it
				// sent so the test can confirm the cancel reached the agent over
				// the wire, not only the event stream.
				var res acp.PermissionResponse
				_ = json.Unmarshal(msg.Result, &res)
				update(acp.SessionUpdate{
					Kind:    acp.UpdateKindAgentMessageChunk,
					Content: json.RawMessage(`{"type":"text","text":"wire-outcome:` + res.Outcome.Outcome + `"}`),
				})
				if script == "permission-cancel-wait" && pendingPrompt != 0 {
					// This agent ends the cancelled turn only once its open
					// permission request is answered.
					reply(pendingPrompt, map[string]any{"stopReason": "cancelled"})
					pendingPrompt = 0
				}
				continue
			}
			// The permission answer came back; finish the turn, naming the
			// option chosen.
			var res acp.PermissionResponse
			_ = json.Unmarshal(msg.Result, &res)
			text, _ := json.Marshal("done " + res.Outcome.OptionID)
			update(acp.SessionUpdate{
				Kind:    acp.UpdateKindAgentMessageChunk,
				Content: json.RawMessage(`{"type":"text","text":` + string(text) + `}`),
			})
			if pendingPrompt != 0 {
				reply(pendingPrompt, map[string]any{"stopReason": "end_turn"})
			}

		case msg.Method == acp.MethodSessionClose:
			if script == "diagnostics" {
				// kiro rejects session/close with an error carrying no id.
				send(map[string]any{
					"jsonrpc": "2.0",
					"error": map[string]any{
						"code": -32601, "message": "Method not found", "data": "session/close",
					},
				})
			}
			// A real agent finishes its end-of-session work and exits, which
			// closes the stream and releases the shutdown grace early.
			os.Exit(0)

		case msg.Method == acp.MethodSessionCancel:
			// This agent abandons its open permission request and ends the turn
			// on cancel; cancelling the request itself is the client's job.
			// permission-cancel-wait instead waits for that answer.
			if script == "permission-cancel" && pendingPrompt != 0 {
				reply(pendingPrompt, map[string]any{"stopReason": "cancelled"})
				pendingPrompt = 0
			}

		default:
			if msg.ID != nil {
				reply(*msg.ID, map[string]any{})
			}
		}
	}
	lingerIfAsked()
	os.Exit(0)
}

var _ = exec.Command // kept for clarity about what the backend does

// fakeToolServer is the fake agent's MCP client for the caller tool server.
type fakeToolServer struct {
	raw          string
	srv          acp.MCPServer
	list, unauth string
}

// post sends one JSON-RPC message with the declared headers and returns the
// body, or the error.
func (f fakeToolServer) post(body string) string {
	req, err := http.NewRequest("POST", f.srv.URL, strings.NewReader(body))
	if err != nil {
		return "error: " + err.Error()
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range f.srv.Headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "error: " + err.Error()
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return string(data)
}

// status is the HTTP status of a tools/list sent with or without the
// declared headers.
func (f fakeToolServer) status(withHeaders bool) string {
	req, _ := http.NewRequest("POST", f.srv.URL, strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"tools/list"}`))
	if withHeaders {
		for k, v := range f.srv.Headers {
			req.Header.Set(k, v)
		}
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "error: " + err.Error()
	}
	res.Body.Close()
	return res.Status
}

func TestDiagnosticsReachTheCallerInsteadOfVanishing(t *testing.T) {
	// The client stopped discarding unattributable errors in v0.2.1, but the
	// backend then dropped them by not wiring the handler, which is the same
	// bug one layer up. kiro answers session/close with an id-less error, so
	// this is not hypothetical.
	var mu sync.Mutex
	var seen []string

	b := backendRunning(t, "diagnostics")
	b.OnDiagnostic = func(msg string) {
		mu.Lock()
		seen = append(seen, msg)
		mu.Unlock()
	}

	sess, err := b.Open(context.Background(), driver.SessionConfig{
		RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := sess.Prompt(context.Background(), driver.TextInput("go")); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	collect(t, sess.Events(), 4, 3*time.Second)
	_ = sess.Close()

	mu.Lock()
	defer mu.Unlock()
	var peerErr, unhandled bool
	for _, m := range seen {
		if strings.Contains(m, "unattributed error") && strings.Contains(m, "Method not found") {
			peerErr = true
		}
		if strings.Contains(m, "does not implement") && strings.Contains(m, "_kiro.dev/telemetry") {
			unhandled = true
		}
	}
	if !peerErr {
		t.Errorf("an id-less agent error never reached the caller; saw %v", seen)
	}
	if !unhandled {
		t.Errorf("an unimplemented method call never reached the caller; saw %v", seen)
	}
}

func TestDiagnosticsAreOptional(t *testing.T) {
	// A nil hook must discard rather than crash, so a caller that does not
	// care is not forced to supply one.
	b := backendRunning(t, "diagnostics")
	sess, err := b.Open(context.Background(), driver.SessionConfig{
		RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := sess.Prompt(context.Background(), driver.TextInput("go")); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	collect(t, sess.Events(), 4, 3*time.Second)
	if err := sess.Close(); err != nil {
		t.Logf("close: %v", err)
	}
}

// errorsIn is the error payloads among events.
func errorsIn(events []ap.AgentEvent) []ap.ErrorPayload {
	var out []ap.ErrorPayload
	for _, ev := range events {
		if ev.Type == ap.AgentEventError {
			p, _ := ap.PayloadAs[ap.ErrorPayload](ev, ap.AgentEventError)
			out = append(out, p)
		}
	}
	return out
}

func TestAPromptThatNeverStartsFailsInsteadOfHanging(t *testing.T) {
	b := backendRunning(t, "silent")
	b.FirstEventTimeout = 300 * time.Millisecond
	sess, err := b.Open(context.Background(), driver.SessionConfig{RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir()})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.(driver.Killer).Kill()
	start := time.Now()
	if err := sess.Prompt(context.Background(), driver.TextInput("hello")); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	var got []ap.AgentEvent
	deadline := time.After(5 * time.Second)
	for len(errorsIn(got)) == 0 {
		select {
		case ev := <-sess.Events():
			got = append(got, ev)
		case <-deadline:
			t.Fatalf("no error within 5s of a prompt the agent never answered; events %v", typesOf(got))
		}
	}
	if took := time.Since(start); took < 300*time.Millisecond {
		t.Errorf("failed after %s, before the bound", took)
	}
	e := errorsIn(got)[0]
	if e.Code != driver.CodeNoResponse {
		t.Errorf("code = %q, want %q", e.Code, driver.CodeNoResponse)
	}
	if !strings.Contains(e.Message, "300ms") || !strings.Contains(e.Message, "waiting for backend") {
		t.Errorf("message %q names neither the bound nor the agent's stderr", e.Message)
	}
	// The turn is reported once: nothing more arrives for it.
	for _, ev := range collect(t, sess.Events(), 1, 300*time.Millisecond) {
		if ev.Type == ap.AgentEventError || ev.Type == ap.AgentEventTurnCompleted {
			t.Errorf("turn reported again: %s", ev.Type)
		}
	}
}

func TestTheFirstEventBoundDoesNotCutAWorkingTurn(t *testing.T) {
	b := backendRunning(t, "slow-turn")
	b.FirstEventTimeout = 400 * time.Millisecond
	sess, err := b.Open(context.Background(), driver.SessionConfig{RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir()})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()
	if err := sess.Prompt(context.Background(), driver.TextInput("hello")); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	var got []ap.AgentEvent
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-sess.Events():
			got = append(got, ev)
			if ev.Type == ap.AgentEventTurnCompleted {
				if errs := errorsIn(got); len(errs) > 0 {
					t.Errorf("a turn that started within the bound failed: %+v", errs)
				}
				return
			}
		case <-deadline:
			t.Fatalf("turn did not complete; events %v", typesOf(got))
		}
	}
}

// A usage_update is the window's fill.
func TestUsageUpdateIsTheContextFill(t *testing.T) {
	b := backendRunning(t, "usage")
	sess, err := b.Open(context.Background(), driver.SessionConfig{RunID: "r", ChatID: "c", WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if err := sess.Prompt(context.Background(), driver.TextInput("hi")); err != nil {
		t.Fatal(err)
	}
	got := collect(t, sess.Events(), 4, 5*time.Second)
	ev, ok := findEvent(got, ap.AgentEventContextUpdated)
	if !ok {
		t.Fatalf("no context.updated in %v", typesOf(got))
	}
	if c, _ := ap.PayloadAs[ap.ContextUpdatedPayload](ev, ap.AgentEventContextUpdated); c.UsedTokens != 52000 || c.MaxTokens != 200000 {
		t.Errorf("context = %+v", c)
	}
}

func TestATurnWithNothingInItIsDiagnosedWithStderr(t *testing.T) {
	b := backendRunning(t, "no-work")
	var mu sync.Mutex
	var diags []string
	b.OnDiagnostic = func(s string) { mu.Lock(); diags = append(diags, s); mu.Unlock() }
	sess, err := b.Open(context.Background(), driver.SessionConfig{RunID: "run_1", ChatID: "chat_1", WorkDir: t.TempDir()})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()
	if err := sess.Prompt(context.Background(), driver.TextInput("hello")); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	got := collect(t, sess.Events(), 3, 5*time.Second)
	if _, ok := findEvent(got, ap.AgentEventTurnCompleted); !ok {
		t.Fatalf("turn did not complete; events %v", typesOf(got))
	}
	mu.Lock()
	defer mu.Unlock()
	for _, d := range diags {
		if strings.Contains(d, "stopReason end_turn") && strings.Contains(d, "HTTP 401: User not found.") {
			return
		}
	}
	t.Errorf("no diagnostic names the empty turn and the agent's stderr: %q", diags)
}

// lockedBuffer is a strings.Builder safe for the stderr copier and a reader.
type lockedBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestAFailedOpenQuotesTheAgentsStderr(t *testing.T) {
	b := backendRunning(t, "die-on-init")
	var buf lockedBuffer
	b.Stderr = &buf
	_, err := b.Open(context.Background(), driver.SessionConfig{WorkDir: t.TempDir()})
	if err == nil {
		t.Fatal("open succeeded against an agent that died")
	}
	if !strings.Contains(err.Error(), "unknown provider") {
		t.Errorf("error %q does not quote the agent's stderr", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(buf.String(), "unknown provider") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(buf.String(), "unknown provider") {
		t.Errorf("Stderr received %q, not the agent's stderr", buf.String())
	}
}

func TestAnAgentDyingMidTurnQuotesItsStderr(t *testing.T) {
	b := backendRunning(t, "crash-mid-turn")
	sess, err := b.Open(context.Background(), driver.SessionConfig{WorkDir: t.TempDir()})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sess.Close()
	if err := sess.Prompt(context.Background(), driver.TextInput("go")); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	errs := errorsIn(untilClosed(t, sess.Events(), 5*time.Second))
	if len(errs) != 1 || !strings.Contains(errs[0].Message, "backend went away") {
		t.Errorf("errors %+v do not quote the agent's stderr", errs)
	}
}
