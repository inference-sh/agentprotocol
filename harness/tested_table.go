package harness

// ciGreen is the evidence most rows share: the agent's harness-test
// workflow (belt-sh/harness-test, .github/workflows/<agent>.yml) finished
// green with this version installed, every job passing, including the
// session job ("test (acp)") that drives the agent through its DriverKind
// backend. Versions are read from each green run's "→ version:" log line;
// the runs searched were 2026-09-20 to 2026-09-24, each run pinned to the
// agentprotocol release harness-test required that day.
const ciGreen = "harness-test CI green, session job included, 2026-09-20..24"

// pinnedGreen is the evidence for a version below what CI installed: every
// job of the agent's harness-test workflow (each mode from --modes-for, with
// mock hooks and with belt hooks) passed in harness-test's container with
// that version installed by `harness-test --agent-version`, 2026-09-25.
const pinnedGreen = "harness-test's CI jobs green with --agent-version, 2026-09-25"

// nightlyGreen is the evidence for Max since agentprotocol took over the
// suite: every run of agentprotocol's nightly workflow (each agent's
// --modes-for modes, surface, direct and probes) passed with this version
// installed, a check the registry records as a known issue for it counting
// as passed. Read from each agent's surface-<agent>/<agent>.version.
const nightlyGreen = "agentprotocol nightly 43427768277 green, 2026-11-13"

// testedTable is Tested per agent. Min is the oldest version with evidence,
// Max the newest; nothing between is claimed beyond what the Evidence says.
// Max is raised past the table by the agent's history (raiseTested); raise
// it here only for a release the history does not have green;
// extend Min only with a green run pinned to the older version (README,
// "Supported versions").
var testedTable = map[string]TestedVersions{
	"claude": {Min: "2.1.281", Max: "2.1.323",
		Evidence: nightlyGreen + " (2.1.323); " + ciGreen + " (2.1.281, 2.1.282; 2.1.278 and 2.1.280 passed only in runs without the session job, which claude, codex, cursor and pi have run since harness-test c80ec93 on 2026-09-24); " +
			"agentprotocol CI pins 2.1.281 for the claude driver's real-binary tests"},
	"codex": {Min: "0.156.1", Max: "0.169.0",
		Evidence: nightlyGreen + " (0.169.0); " + ciGreen + " (0.156.1; 0.155.1 passed only in runs without the session job); agentprotocol CI pins 0.156.1; codexapp is generated from 0.156.1"},
	"copilot": {Min: "1.0.86", Max: "1.0.110",
		Evidence: nightlyGreen + " (1.0.110); " + ciGreen + " (1.0.86, 1.0.87, 1.0.88)"},
	"cursor": {Min: "2026.07.23", Max: "2026.11.11",
		Evidence: nightlyGreen + " (2026.11.11); " + ciGreen + " (2026.09.23-86fc751; 2026.09.18-9a7762b passed only in runs without the session job); " +
			pinnedGreen + " (2026.07.23-e383d2b; the session job alone also for 2026.08.04-aaa8809, 2026.08.25-3e8eec8 and 2026.09.18-9a7762b). " +
			"Before 2026.07.23 --endpoint defaults to https://api2.cursor.sh and does not read CURSOR_API_ENDPOINT (.env() added in 2026.07.23), " +
			"so harness-test's mock is never reached: 2026.05.16-0338208 to 2026.07.01-41b2de7 fail session/new with \"Failed to initialize session services\". " +
			"Pointed at the mock with -e, 2026.05.16-0338208 completes an ACP turn, but its prompt and stop hooks do not fire"},
	"droid": {Min: "0.223.0", Max: "1.10.0",
		Evidence: nightlyGreen + " (1.10.0); " + ciGreen + " (0.223.0, 0.223.2, 0.225.1, 0.225.2, 0.226.1, 0.226.2)"},
	"gemini": {Min: "0.60.0", Max: "0.68.0",
		Evidence: nightlyGreen + " (0.68.0); " + ciGreen + " (0.60.0, 0.61.0)"},
	"goose": {Min: "1.51.0", Max: "1.59.0",
		Evidence: nightlyGreen + " (1.59.0); " + ciGreen + " (1.51.0, 1.52.0)"},
	"grok": {Min: "1.0.34", Max: "1.0.77",
		Evidence: nightlyGreen + " (1.0.77); " + ciGreen + " (1.0.34, 1.0.40, 1.0.41)"},
	"hermes": {Min: "0.13.0", Max: "0.19.0",
		Evidence: ciGreen + " (0.19.0); " + pinnedGreen + " (0.13.0, the first release on PyPI, and 0.14.0). " +
			"Before 0.18.0 a turn whose model call fails ends with end_turn and no update, the provider's error on stderr only"},
	"kilo": {Min: "7.7.5", Max: "7.8.27",
		Evidence: nightlyGreen + " (7.8.27); " + ciGreen + " (7.7.5, 7.7.6, 7.7.7, 7.7.9)"},
	"kimi": {Min: "2.0.2", Max: "2.6.1",
		Evidence: nightlyGreen + " (2.6.1); " + ciGreen + " (2.0.2, 2.1.0, 2.1.1)"},
	"kiro": {Min: "2.22.1", Max: "3.3.0",
		Evidence: nightlyGreen + " (3.3.0); " + ciGreen + " (2.22.1, 2.23.1, 2.24.0)"},
	"omp": {Min: "18.2.6", Max: "18.20.0",
		Evidence: nightlyGreen + " (18.20.0); " + ciGreen + " (18.2.6, 18.2.7, 18.2.8, 18.2.11, 18.3.0)"},
	"opencode": {Min: "1.18.31", Max: "1.19.5",
		Evidence: nightlyGreen + " (1.19.5); " + ciGreen + " (1.18.31, 1.18.32)"},
	"pi": {Min: "0.87.1", Max: "1.5.2",
		Evidence: nightlyGreen + " (1.5.2); " + ciGreen + " (0.87.1; 0.86.0, 0.86.1 and 0.87.0 passed only in runs without the session job); agentprotocol CI pins 0.87.1 for the pi driver's real-binary tests"},
	"qwen": {Min: "0.24.1", Max: "0.27.3",
		Evidence: nightlyGreen + " (0.27.3); " + ciGreen + " (0.24.1 through 0.24.5)"},
	// windsurf has no CLI: nothing to run, so nothing tested.
}

// requiresTable is Requires per agent: set only where a capability the
// session driver depends on is known to be missing below the version.
// Every other agent is refused at no version.
var requiresTable = map[string]Requirement{
	"pi": {Version: "0.80.4", Capability: "RPC agent_settled event, which the pi driver ends a turn on",
		Evidence: "pi CHANGELOG 0.80.4: \"Added extension and RPC agent_settled events\"; driver/pi.go closes a turn only on agent_settled"},
	"codex": {Version: "0.56.0", Capability: "app-server thread and turn API (thread/start, turn/start)",
		Evidence: "codex-rs/app-server-protocol/src/protocol/common.rs: thread/start, thread/resume, turn/start, turn/interrupt, turn/completed and item/* are at tag rust-v0.56.0 and absent at rust-v0.55.0"},
	// cursor: not set. `cursor-agent acp` (hidden, command("acp")) is in every
	// bundle read, 2025.12.17-996666f through 2026.09.23-86fc751; no version
	// without it has been found.
}

// upgradeCmds are UpgradeCmd where InstallCmd does not upgrade.
var upgradeCmds = map[string][]string{
	// pip install is a no-op for an installed package; --upgrade fetches the
	// latest release.
	"hermes": {"pip", "install", "--upgrade", "--break-system-packages", "hermes-agent[acp]"},
}

// features are Features per agent: what exists only from (or until) some
// version, with where that is recorded.
var features = map[string]map[string]VersionRange{
	"pi": {
		// --session-id, which the pi driver resumes a session with: "Added
		// --session-id to let CLI callers use an exact project-local session
		// ID" (pi CHANGELOG, 0.76.0).
		FeatureSessionID: {From: "0.76.0"},
	},
	"qwen": {
		// 0.30.0 lists skills to the model by name only, in a
		// <system-reminder> ("Names only; ... Use the Skill tool's `query`
		// parameter to read a skill's description"): settings
		// skills.listing defaults to "names" ("full" restores descriptions).
		// Measured against the mock: 0.29.10 sends the description, 0.30.0
		// only the name.
		FeatureSkillDescriptions: {Before: "0.30.0"},
	},
	"codex": {
		// turn/steer, which the codex driver sends a prompt into a running
		// turn with: in app-server-protocol common.rs at rust-v0.99.0, absent
		// at rust-v0.98.0.
		FeatureTurnSteer: {From: "0.99.0"},
		// Every built-in tool off, which the codex driver's OnlyCallerTools
		// needs: up to rust-v0.145.0 core/src/tools/spec_plan.rs registers
		// update_plan unconditionally; from rust-v0.146.0
		// tools.update_plan.enabled turns it off. Measured against the
		// mock: 0.137.0 still offers update_plan, 0.148.0 and 0.156.1 offer
		// only the caller's tools.
		FeatureOnlyCallerTools: {From: "0.146.0"},
		// Skill descriptions in the developer message's skills catalog:
		// rust-v0.176.0 (#65812, "Omit skill descriptions from model-facing
		// catalogs by default") lists each skill as name and SKILL.md path;
		// features.omit_skill_descriptions=false restores them. Measured
		// with `codex debug prompt-input`: 0.175.0 sends the description,
		// 0.177.4 only "harness-probe: (file: r0/harness-probe/SKILL.md)".
		FeatureSkillDescriptions: {Before: "0.176.0"},
	},
}

// FeatureTurnSteer is codex app-server's turn/steer request.
const FeatureTurnSteer = "turn-steer"

// FeatureOnlyCallerTools is an agent that can run with none of its own
// tools, only the caller's.
const FeatureOnlyCallerTools = "only-caller-tools"

// FeatureSessionID is an agent's --session-id flag.
const FeatureSessionID = "session-id"

// FeatureSkillDescriptions is an agent that sends each installed skill's
// description to the model. Without it the model sees the skill's name (and
// path) only and has to open the skill to learn what it is for.
const FeatureSkillDescriptions = "skill-descriptions"

func init() {
	for name, t := range testedTable {
		decorate("testedTable", name, func(h *Harness) { h.Tested = raiseTested(name, t) })
	}
	for name, r := range requiresTable {
		decorate("requiresTable", name, func(h *Harness) { h.Requires = r })
	}
	for name, cmd := range upgradeCmds {
		decorate("upgradeCmds", name, func(h *Harness) { h.UpgradeCmd = cmd })
	}
	for name, f := range features {
		decorate("features", name, func(h *Harness) { h.Features = f })
	}
}

// raiseTested is t with Max raised to the newest version the agent's
// history has a green run of, when that is newer: the History workflow
// records each nightly, so a release the nightly passed on counts as tested
// without an edit here.
func raiseTested(name string, t TestedVersions) TestedVersions {
	h, ok := AgentHistory(name)
	if !ok {
		return t
	}
	for i := len(h.Versions) - 1; i >= 0; i-- {
		v := h.Versions[i]
		if !v.Green {
			continue
		}
		if t.Max == "" || !versionAtLeast(t.Max, v.Version) {
			if t.Min == "" {
				t.Min = v.Version
			}
			t.Max = v.Version
			src := v.Last
			if len(v.Sources) > 0 {
				src = v.Sources[len(v.Sources)-1] + ", " + v.Last
			}
			t.Evidence += "; green in the conformance history (" + v.Version + ": " + src + ")"
		}
		break
	}
	return t
}
