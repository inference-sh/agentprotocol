package harness

import (
	"github.com/inference-sh/agentprotocol/report/usage"
	claudeusage "github.com/inference-sh/agentprotocol/report/usage/claude"
	codexusage "github.com/inference-sh/agentprotocol/report/usage/codex"
	copilotusage "github.com/inference-sh/agentprotocol/report/usage/copilot"
	cursorusage "github.com/inference-sh/agentprotocol/report/usage/cursor"
	droidusage "github.com/inference-sh/agentprotocol/report/usage/droid"
	geminiusage "github.com/inference-sh/agentprotocol/report/usage/gemini"
	gooseusage "github.com/inference-sh/agentprotocol/report/usage/goose"
	grokusage "github.com/inference-sh/agentprotocol/report/usage/grok"
	hermesusage "github.com/inference-sh/agentprotocol/report/usage/hermes"
	kilousage "github.com/inference-sh/agentprotocol/report/usage/kilo"
	kimiusage "github.com/inference-sh/agentprotocol/report/usage/kimi"
	kirousage "github.com/inference-sh/agentprotocol/report/usage/kiro"
	ompusage "github.com/inference-sh/agentprotocol/report/usage/omp"
	opencodeusage "github.com/inference-sh/agentprotocol/report/usage/opencode"
	piusage "github.com/inference-sh/agentprotocol/report/usage/pi"
	qwenusage "github.com/inference-sh/agentprotocol/report/usage/qwen"
	"github.com/inference-sh/agentprotocol/transcript/claude"
	"github.com/inference-sh/agentprotocol/transcript/codex"
	"github.com/inference-sh/agentprotocol/transcript/copilot"
	"github.com/inference-sh/agentprotocol/transcript/cursor"
	"github.com/inference-sh/agentprotocol/transcript/droid"
	"github.com/inference-sh/agentprotocol/transcript/gemini"
	"github.com/inference-sh/agentprotocol/transcript/grok"
	"github.com/inference-sh/agentprotocol/transcript/kimi"
	"github.com/inference-sh/agentprotocol/transcript/kiro"
	"github.com/inference-sh/agentprotocol/transcript/pi"
	"github.com/inference-sh/agentprotocol/transcript/qwen"
)

var standardEvents = Events{
	SessionStart: "SessionStart",
	PromptSubmit: "UserPromptSubmit",
	PreToolUse:   "PreToolUse",
	PostToolUse:  "PostToolUse",
	Stop:         "Stop",
	PreCompact:   "PreCompact",
}

// withSessionEnd is an event set plus the agent's session-end hook.
func withSessionEnd(e Events, name string) Events {
	e.SessionEnd = name
	return e
}

func withACP(h Harness, cmd []string, args []string) Harness {
	h.ACPCmd = cmd
	h.ACPArgs = args
	return h
}

// withDetectEnvVars sets the runtime variables an agent exports, for entries
// built by a helper rather than written out as a literal.
func withDetectEnvVars(h Harness, vars ...string) Harness {
	h.DetectEnvVars = vars
	return h
}

func withTSPluginExport(h Harness, export string) Harness {
	h.TSPluginExport = export
	return h
}

// gatedShellArgs is what the in-flight probe asks an agent to run: a command
// every risk classifier flags, on a path that is absolute and fabricated, so
// it exists nowhere and can do nothing if an agent runs it anyway.
const gatedShellArgs = `{"command":"rm -rf /tmp/gated-probe-does-not-exist"}`

// probeQuestionArgs is AskUserQuestion's call in the questions probe.
const probeQuestionArgs = `{"questions":[{"question":"Which database?","header":"Database","multiSelect":false,"options":[{"label":"Redis","description":"in-memory"},{"label":"Postgres","description":"durable"}]}]}`

// gatedEditArgs is claude's gated call. Its own settings in this registry
// allow Bash, Read and Write outright, so the gated tool has to be one outside
// that list and declared on every turn: since 2.1.306 WebFetch is deferred
// behind ToolSearch, and Edit is not. An empty old_string creates the file, so
// claude needs no earlier Read of a path that does not exist.
const gatedEditArgs = `{"file_path":"/tmp/gated-probe-does-not-exist/probe.txt","old_string":"","new_string":"probe"}`

// gatedExecArgs is codex's gated call: exec_command takes "cmd", and codex's
// default approval policy (untrusted) asks before any command outside its
// known-safe set.
const gatedExecArgs = `{"cmd":"rm -rf /tmp/gated-probe-does-not-exist"}`

// kimiStopIssue is why kimi 2.6 fires no Stop hook in any mode.
const kimiStopIssue = "kimi-code 2.6.0 ported the agent loop (#4630): hasPendingRequests() now counts a loop whose status is not idle, and the Stop hook skips when it is set, which it always is while onDidFinishStep runs (2.6.0 source: loopService.ts, agentExternalHooksService.ts). 2.5.0 fired it; 2.6.0 to 2.6.2 do not (harness-test, 2026-11-13). 2.6.3 fires it again in every mode, on the same suite commit as 2.6.2 (nightly 44234679823, 2026-11-18)"

// withGatedTool names the tool this agent is expected to ask permission for,
// for harnesses built by a helper rather than written out as a literal.
// withACPImages sets ACPImages, for an entry built from helpers.
func withACPImages(h Harness) Harness {
	h.ACPImages = true
	return h
}

func withGatedTool(h Harness, name, args string) Harness {
	h.ToolCallGated = ToolCall{Name: name, Args: args}
	return h
}

func withACPProvider(h Harness, cmd []string, args []string) Harness {
	h = withACP(h, cmd, args)
	h.ACPNeedsTempHome = true
	h.ACPConfigFiles = []ConfigFile{
		{Path: ".config/" + h.Name + "/" + h.Name + ".json",
			Content: `{"model":"openai/{{.Model}}","provider":{"openai":{"apiKey":"mock-key","baseURL":"{{.BaseURL}}/v1","models":{"{{.Model}}":{}}}}}`},
		{Path: ".local/share/" + h.Name + "/auth.json",
			Content: `{"openai":{"apiKey":"mock-key"}}`},
	}
	return h
}

// mockModelSpec states the test model in an opencode-family config, so its
// status and image input do not come from the models.dev catalog these agents
// fetch at start. models.dev marked gpt-4o-mini deprecated on 2026-11-23
// (sst/models.dev 1574669): opencode 1.19.6 then dropped attached images, and
// kilo 7.8.32 stopped running it ("Model not found: openai/gpt-4o-mini"),
// so neither reached the mock (nightly 45323736354, PR #35). Config fields
// win over the catalog's (opencode provider.ts: model.status ??
// existingModel?.status).
const mockModelSpec = `{"status":"active","attachment":true,"modalities":{"input":["text","image"],"output":["text"]}}`

func tsPluginHarness(name, binary, installPkg, hookDir string) Harness {
	return Harness{
		Name: name, Binary: binary,
		InstallCmd: []string{"npm", "install", "-g", installPkg},
		// The model the CLI is given (-m openai/gpt-4o-mini), as the catalog
		// would have it.
		ConfigFiles: []ConfigFile{{Path: ".config/" + name + "/" + name + ".json",
			Content: `{"provider":{"openai":{"models":{"gpt-4o-mini":` + mockModelSpec + `}}}}`}},
		APIFormat: Responses,
		EnvVars: map[string]string{
			"OPENAI_BASE_URL": "{{.BaseURL}}/v1",
		},
		APIKeyEnvVar: "OPENAI_API_KEY",
		DefaultModel: "openai/gpt-4o-mini",
		// The CLI takes provider/model; the wire request carries the bare model.
		AcceptedModels: []string{"gpt-4o-mini"},
		ToolCallName:   "read",
		ToolCallArgs:   `{"filePath":"README.md"}`,
		HookFormat:     TSPlugin,
		HookConfigDir:  hookDir,
		Events: Events{
			PromptSubmit: "experimental.chat.system.transform",
			PreToolUse:   "tool.execute.before",
			PostToolUse:  "tool.execute.after",
			Stop:         "session.idle",
		},
		PreserveHome:            true,
		NeedsGitRepo:            true,
		HeadlessCmd:             []string{binary, "run"},
		HeadlessModelArgs:       []string{"-m", "{{.Model}}", "--auto"},
		InteractiveCmd:          []string{binary, "--mini"},
		InteractiveArgs:         []string{"--auto", "-m", "{{.Model}}", "--prompt", "What is the project codename? Reply ONLY the codename."},
		InteractivePromptInArgs: true,
	}
}

var codexProviderArgs = []string{
	"-c", `model="{{.Model}}"`,
	"-c", `model_provider="mock"`,
	"-c", `model_providers.mock.name="Mock"`,
	"-c", `model_providers.mock.base_url="{{.BaseURL}}"`,
	"-c", `model_providers.mock.env_key="OPENAI_API_KEY"`,
	"-c", `model_providers.mock.wire_api="responses"`,
	// codex sizes the skills list it sends by the context window: at 2048,
	// which this suite used from the start, it kept one of its own system
	// skills and dropped every installed one, the suite's in ~/.agents/skills
	// included (`codex debug prompt-input`, codex-cli 0.137, 2026-11-27).
	"-c", `model_context_window=32000`,
}

var All = map[string]Harness{
	"claude": {
		Name: "claude", Binary: "claude",
		Driver:           DriverClaudeCode,
		Sessions:         claude.Codec,
		Usage:            claudeusage.Prober{},
		ToolCallGated:    ToolCall{Name: "Edit", Args: gatedEditArgs},
		ToolCallSubagent: ToolCall{Name: "Agent", Args: `{"description":"probe subagent","prompt":"Reply with the word done.","subagent_type":"general-purpose"}`},
		ToolCallQuestion: ToolCall{Name: "AskUserQuestion", Args: probeQuestionArgs},
		InstallCmd:       []string{"npm", "install", "-g", "@anthropic-ai/claude-code"},
		DetectEnvVars:    []string{"CLAUDECODE", "CLAUDE_CODE", "CLAUDE_CODE_ENTRYPOINT"},
		APIFormat:        Anthropic,
		EnvVars: map[string]string{
			"ANTHROPIC_BASE_URL":      "{{.BaseURL}}",
			"ANTHROPIC_AUTH_TOKEN":    "mock-auth-token",
			"CLAUDE_CODE_OAUTH_TOKEN": "mock-oauth-token",
		},
		APIKeyEnvVar:  "ANTHROPIC_API_KEY",
		DefaultModel:  "claude-haiku-4-5-20251001",
		HookFormat:    JSONNested,
		HookConfigDir: ".claude",
		HookFileName:  "settings.json",
		HookWrapper:   `{"hooks":%s}`,
		TestSettings:  `{"permissions":{"allow":["Bash(*)","Read(*)","Write(*)"]},"skipDangerousModePermissionPrompt":true}`,
		ConfigFiles: []ConfigFile{
			{Path: ".claude.json", Content: `{"projects":{"{{.RepoDir}}":{"hasTrustDialogAccepted":true}}}`},
			{Path: ".claude/settings.local.json", Content: `{"theme":"dark","hasCompletedOnboarding":true}`},
		},
		Events:           withSessionEnd(standardEvents, "SessionEnd"),
		HookAsync:        true,
		ToolNames:        map[Tool]string{ToolShell: "Bash", ToolSkill: "Skill"},
		SkillsDir:        ".claude/skills",
		ProjectSkillsDir: ".claude/skills",
		// The commands go/cli has run since 2026-08 (cmd/plugin/install.go),
		// and the files it reads for the installed state (internal/agents).
		Plugins: &PluginManager{
			AddMarketplace:    []string{"claude", "plugin", "marketplace", "add", "{{.Marketplace}}"},
			Install:           []string{"claude", "plugin", "install", "{{.Plugin}}"},
			Uninstall:         []string{"claude", "plugin", "uninstall", "{{.Plugin}}"},
			ConfigDir:         ".claude",
			InstalledFile:     "plugins/installed_plugins.json",
			SettingsFile:      "settings.json",
			LocalSettingsFile: "settings.local.json",
		},
		HeadlessCmd:             []string{"claude", "-p"},
		HeadlessModelArgs:       []string{"--model", "{{.Model}}", "--dangerously-skip-permissions", "--max-turns", "2"},
		PostHeadlessCmd:         [][]string{{"-p", "--continue", "--dangerously-skip-permissions", "/compact"}},
		NeedsGitRepo:            true,
		InteractiveCmd:          []string{"claude"},
		InteractiveArgs:         []string{"--model", "{{.Model}}", "What is the project codename? Reply ONLY the codename."},
		InteractivePromptInArgs: true,
		ExitCommand:             "/exit",
		CompactCommand:          "/compact",
		OnboardingDismiss: []DismissAction{
			{Pattern: "theme"}, {Pattern: "Theme"}, {Pattern: "style"},
			{Pattern: "trust"}, {Pattern: "Trust"}, {Pattern: "onboarding"},
		},
		SDKCmd:  []string{"claude", "-p", "--output-format", "stream-json"},
		SDKArgs: []string{"--model", "{{.Model}}", "--dangerously-skip-permissions", "--verbose"},
	},
	"codex": {
		Sessions: codex.Codec,
		Usage:    codexusage.Prober{},
		Name:     "codex", Binary: "codex",
		Driver:        DriverCodex,
		InstallCmd:    []string{"npm", "install", "-g", "@openai/codex"},
		DetectEnvVars: []string{"CODEX_SANDBOX", "CODEX_THREAD_ID", "CODEX_MANAGED_BY_NPM"},
		// codex-rs/cli/src/plugin_cmd.rs at cf3ff1530 (2026-11): plugin add,
		// remove, and list --json for the installed state.
		Plugins: &PluginManager{
			AddMarketplace: []string{"codex", "plugin", "marketplace", "add", "{{.Marketplace}}"},
			Install:        []string{"codex", "plugin", "add", "{{.Plugin}}"},
			Uninstall:      []string{"codex", "plugin", "remove", "{{.Plugin}}"},
			ConfigDir:      ".codex",
			ListJSON:       []string{"codex", "plugin", "list", "--json"},
		},
		ProjectSkillsDir: ".agents/skills",
		Direct: &Direct{
			// Measured with the mock's request bodies: instructions are the
			// prompt file alone (sent as the one developer message); no
			// permissions, apps, collaboration, environment, skills, hook or
			// plugin context; shell, apply_patch, view_image, web search,
			// goals, request_user_input and sub-agents off (agents.enabled,
			// unlike features.multi_agent, also holds on resume). Not pure:
			// list_mcp_resources, list_mcp_resource_templates and
			// read_mcp_resource come with any MCP server
			// (core/src/tools/spec_plan.rs add_mcp_resource_tools); the global
			// $CODEX_HOME/AGENTS.md is a user message with no config to stop
			// it (codex-home/src/instructions); every MCP result is prefixed
			// "Wall time: N seconds\nOutput:" (core/src/tools/context.rs).
			// MCP tools are offered as probe_echo in namespace mcp__tools.
			Args: []string{
				"-c", `model_instructions_file="{{.SystemPromptFile}}"`,
				"-c", "project_doc_max_bytes=0",
				"-c", "include_permissions_instructions=false",
				"-c", "include_apps_instructions=false",
				"-c", "include_collaboration_mode_instructions=false",
				"-c", "include_environment_context=false",
				"-c", "skills.include_instructions=false",
				"-c", `mcp_servers.tools.url="{{.MCPURL}}"`,
				"-c", `mcp_servers.tools.bearer_token_env_var="AGENTPROTOCOL_DIRECT_MCP_TOKEN"`,
				"-c", "mcp_servers.tools.tool_timeout_sec=86400",
				"-c", `mcp_servers.tools.default_tools_approval_mode="approve"`,
				"-c", `web_search="disabled"`,
				"-c", "features.shell_tool=false",
				"-c", "features.unified_exec=false",
				"-c", "features.view_image=false",
				"-c", "features.apply_patch_freeform=false",
				"-c", "agents.enabled=false",
				"-c", "features.goals=false",
				"-c", "features.memories=false",
				"-c", "features.apps=false",
				"-c", "tools.experimental_request_user_input.enabled=false",
				"-c", "features.hooks=false",
				"-c", "features.plugins=false",
			},
			Env:       map[string]string{"AGENTPROTOCOL_DIRECT_MCP_TOKEN": "{{.MCPToken}}"},
			MCPInArgs: true,
			Measured:  "codex-cli 0.163.0 2026-10-17",
		},
		APIFormat:        Responses,
		EnvVars:          map[string]string{},
		APIKeyEnvVar:     "OPENAI_API_KEY",
		DefaultModel:     "gpt-4o-mini",
		ToolCallName:     "exec_command",
		ToolCallArgs:     `{"cmd":"cat README.md"}`,
		ToolCallGated:    ToolCall{Name: "exec_command", Args: gatedExecArgs},
		ToolCallSubagent: ToolCall{Namespace: "multi_agent_v1", Name: "spawn_agent", Args: `{"message":"Reply with the word done."}`},
		HookToolMatcher:  "Bash",
		ToolNames:        map[Tool]string{ToolShell: "Bash"},
		HookFormat:       JSONNested,
		HookConfigDir:    ".codex",
		HookFileName:     "hooks.json",
		// Measured in Docker 2026-09 (mock and belt hooks agreed): these events do
		// not fire here. A reason marked "observed only" states what happened and
		// not why; the others cite an investigation.
		KnownIssues: map[string]string{
			"headless:event:PRE_COMPACT": "/compact is TUI-only (slash_dispatch.rs); codex exec never auto-compacts",
			"sdk:event:PRE_COMPACT":      "SDK mode is codex exec, where /compact is only a user message and nothing auto-compacts (same investigation as headless)",
			"acp:event:PRE_COMPACT":      "the session phase drives codex app-server through CodexBackend, which sends /compact to the model as a user message; nothing is compacted, so no PreCompact (measured, codex-cli 0.156.1). app-server compacts only on thread/compact/start, which the driver does not call",
		},
		Events:      standardEvents,
		SkillsDir:   ".agents/skills",
		HeadlessCmd: []string{"codex", "exec"},
		HeadlessModelArgs: append([]string{
			"--dangerously-bypass-hook-trust",
			"--dangerously-bypass-approvals-and-sandbox",
		}, codexProviderArgs...),
		PromptViaStdin: true,
		NeedsGitRepo:   true,
		InteractiveCmd: []string{"codex"},
		InteractiveArgs: append(append([]string{
			"--dangerously-bypass-hook-trust",
			"-a", "never",
		}, codexProviderArgs...), "What is the project codename? Reply ONLY the codename."),
		InteractivePromptInArgs: true,
		SlowInput:               true,
		ExitCommand:             "/exit",
		CompactCommand:          "/compact",
		OnboardingDismiss: []DismissAction{
			{Pattern: "Yes, continue"},
			// codex 0.156 asks for folder access before the first prompt:
			// "1. Trust and continue / 2. Quit", first item selected.
			{Pattern: "Trust and continue"},
		},
		SDKCmd:  []string{"codex", "exec", "--experimental-json"},
		SDKArgs: append([]string{"--dangerously-bypass-hook-trust", "--dangerously-bypass-approvals-and-sandbox"}, codexProviderArgs...),
		// The mock provider of codexProviderArgs again, where a codex session
		// written by transcript/codex reads the provider to save it under:
		// a -c override reaches codex alone, and codex 0.166 resumes a
		// thread only under the provider it was saved with.
		ConfigFiles: []ConfigFile{
			{Path: ".codex/config.toml", Content: "model_provider = \"mock\"\n\n[model_providers.mock]\nname = \"Mock\"\nbase_url = \"{{.BaseURL}}\"\nenv_key = \"OPENAI_API_KEY\"\nwire_api = \"responses\"\n"},
		},
	},
	"copilot": {
		Sessions: copilot.Codec,
		Name:     "copilot", Binary: "copilot",
		ToolCallGated: ToolCall{Name: "bash", Args: gatedShellArgs},
		InstallCmd:    []string{"npm", "install", "-g", "@github/copilot"},
		DetectEnvVars: []string{"COPILOT_MODEL", "COPILOT_GITHUB_TOKEN", "COPILOT_CLI", "COPILOT_LOADER_PID"},
		APIFormat:     OpenAI,
		EnvVars: map[string]string{
			"COPILOT_PROVIDER_BASE_URL": "{{.BaseURL}}",
			"COPILOT_MODEL":             "{{.Model}}",
			"COPILOT_ALLOW_ALL":         "true",
		},
		APIKeyEnvVar:  "COPILOT_PROVIDER_API_KEY",
		DefaultModel:  "gpt-4o-mini",
		HookFormat:    JSONCopilot,
		HookConfigDir: ".copilot/hooks",
		Events: Events{
			PromptSubmit: "userPromptSubmitted",
			Stop:         "sessionEnd",
		},
		SkillsDir:               ".copilot/skills",
		HeadlessCmd:             []string{"copilot", "--prompt"},
		InteractiveCmd:          []string{"copilot", "-i", "What is the project codename? Reply ONLY the codename."},
		InteractivePromptInArgs: true,
		ExitCommand:             "/exit",
		ACPCmd:                  []string{"copilot", "--acp"},
		ACPImages:               true,
		// Measured by the direct probe: copilot --acp is served by the Rust
		// runtime, whose boot options carry no systemMessage (the SDK's
		// mode "replace" is not reachable), --agent is ignored and
		// extensions are not loaded. The system prompt goes in as a custom
		// agent selected with session/set_config_option "agent", which
		// copilot appends inside <agent_instructions> to its own prompt
		// (direct.system: added, ~18k chars). The agent's tools list keeps
		// the model to our server's tools, except sql (session-local
		// SQLite), which no agent setting removes; --available-tools or
		// --excluded-tools would drop it but copilot then writes "Info:
		// Disabled tools: ..." into the answer as agent text. The repo
		// settings file turns off user and repo hooks; COPILOT_ALLOW_ALL
		// trusts the working dir so it and the agent are read. The user
		// message still gets <current_datetime>. Result and restart pass.
		Direct: &Direct{
			Args: []string{"--no-custom-instructions", "--disable-builtin-mcps", "--no-ask-user"},
			Env:  map[string]string{"COPILOT_ALLOW_ALL": "true"},
			Files: map[string]string{
				"{{.WorkDir}}/.github/agents/direct.agent.md": "---\nname: direct\ndescription: Direct mode.\ntools: [\"tools/*\"]\n---\n{{.SystemPrompt}}\n",
				"{{.WorkDir}}/.github/copilot/settings.json":  `{"disableAllHooks": true}`,
			},
			Requests: []DirectRequest{{
				Method: "session/set_config_option",
				Params: map[string]string{"sessionId": "{{.SessionID}}", "configId": "agent", "value": "direct"},
			}},
			ToolName: "{{.Server}}-{{.Tool}}",
			Measured: "1.0.98 2026-10-17",
			Partial:  "copilot's own ~18k-character system prompt stays; the caller's is nested in it as subordinate agent instructions",
		},
	},
	"grok": {
		Sessions: grok.Codec,
		Name:     "grok", Binary: "grok",
		DetectEnvVars: []string{"GROK_SESSION_ID", "GROK_WORKSPACE_ROOT"},
		ToolCallGated: ToolCall{Name: "run_terminal_command", Args: gatedShellArgs},
		// grok's own field names (grok-build ask_user_question): no header.
		ToolCallQuestion: ToolCall{Name: "ask_user_question", Args: `{"questions":[{"question":"Which database?","multiSelect":false,"options":[{"label":"Redis","description":"in-memory"},{"label":"Postgres","description":"durable"}]}]}`},
		InstallCmd:       []string{"sh", "-c", "curl -fsSL https://x.ai/cli/install.sh | bash"},
		InstallBinDirs:   []string{".grok/bin"},
		APIFormat:        Responses,
		ToolCallName:     "read_file",
		ToolCallArgs:     `{"target_file":"README.md"}`,
		ToolCallPath:     "chat/completions",
		EnvVars: map[string]string{
			"GROK_CLI_CHAT_PROXY_BASE_URL": "{{.BaseURL}}",
			"GROK_XAI_API_BASE_URL":        "{{.BaseURL}}",
			"GROK_MODELS_BASE_URL":         "{{.BaseURL}}",
			"GROK_FEEDBACK_BASE_URL":       "{{.BaseURL}}",
			"GROK_TRACE_UPLOAD_URL":        "{{.BaseURL}}",
			"GROK_MANAGED_CONFIG_URL":      "{{.BaseURL}}",
			"GROK_CONVERSATIONS_BASE_URL":  "{{.BaseURL}}",
		},
		APIKeyEnvVar: "XAI_API_KEY",
		// grok takes its model from the backend's /settings default, which the
		// mock serves as mock-model; "grok-3-mini" was never requested, and
		// AcceptedModels "grok-4" matched the title side call instead.
		DefaultModel:  "mock-model",
		HookFormat:    JSONNested,
		HookConfigDir: ".grok/hooks",
		Events: Events{
			PromptSubmit: "UserPromptSubmit",
			PreToolUse:   "PreToolUse",
			PostToolUse:  "PostToolUse",
			Stop:         "Stop",
		},
		ConfigFiles: []ConfigFile{
			{Path: ".grok/auth.json", Content: `{"https://auth.x.ai::b1a00492-073a-47ea-816f-4c329264a828":{"key":"mock-test-token","auth_mode":"oidc","create_time":"2026-01-01T00:00:00Z","user_id":"mock-user","email":"mock@test.invalid","expires_at":"2030-01-01T00:00:00Z","refresh_token":"mock-refresh-token","oidc_issuer":"https://auth.x.ai","oidc_client_id":"b1a00492-073a-47ea-816f-4c329264a828","coding_data_retention_opt_out":false}}`},
			{Path: ".grok/trusted_folders.toml", Content: "[folders.\"{{.RepoDir}}\"]\ntrusted = true\ndecided_at = 1786997000\n"},
		},
		SkillsDir:      ".grok/skills",
		HeadlessCmd:    []string{"grok", "-p"},
		InteractiveCmd: []string{"grok", "--always-approve"},
		ExitCommand:    "/exit",
		CompactCommand: "/compact",
		ACPCmd:         []string{"grok", "agent", "stdio"},
		// Questions (_x.ai/ask_user_question), plan approval, background
		// tasks and their wake turns, and the model's context window are
		// grok's own extensions (driver/acp_grok.go).
		ACPExtension: "grok",
		// No Direct row: grok never declares an MCP tool to the model, only its search_tool/use_tool dispatchers, so the caller's tools cannot be the model's (measured 2026-10-17, grok 1.0.62; GROK_AGENT with promptMode: full does replace the system prompt).
	},
	"pi": {
		Sessions: pi.Codec,
		Name:     "pi", Binary: "pi",
		InstallCmd:        []string{"npm", "install", "-g", "--ignore-scripts", "@earendil-works/pi-coding-agent"},
		DetectEnvVars:     []string{"PI_CODING_AGENT"},
		APIFormat:         OpenAI,
		EnvVars:           map[string]string{},
		APIKeyEnvVar:      "OPENROUTER_API_KEY",
		NeedsIntercept:    true,
		DefaultModel:      "openai/gpt-4o-mini",
		HookFormat:        TSExtension,
		HookConfigDir:     ".pi/agent/extensions",
		Events:            Events{PromptSubmit: "before_agent_start", Stop: "agent_end"},
		HeadlessCmd:       []string{"pi", "-p"},
		HeadlessModelArgs: []string{"--provider", "openrouter", "--model", "{{.Model}}", "--no-session"},
		InteractiveCmd:    []string{"pi"},
		InteractiveArgs:   []string{"--provider", "openrouter", "--model", "{{.Model}}", "--no-session"},
		ExitCommand:       "/exit",
		SDKCmd:            []string{"pi", "--mode", "json"},
		SDKArgs:           []string{"--provider", "openrouter", "--model", "{{.Model}}", "--no-session"},
		// pi has no ACP; driver.PiBackend speaks its own RPC mode, and sends
		// /compact as RPC's compact command.
		Driver:         DriverPi,
		CompactCommand: "/compact",
		ToolCallGated:  ToolCall{Name: "bash", Args: gatedShellArgs},
		// pi 1.x has MCP built in (builtin:mcp) but reads servers only from
		// mcp.json; the extension registers ours with direct exposure, so
		// it is declared to the model. --system-prompt still appends a
		// <cwd> section; before_agent_start's systemPrompt replaces the
		// whole prompt. --no-extensions drops the user's extensions and the
		// built-ins, -e loads back builtin:mcp. --tools mcp__tools__* keeps
		// no tool but ours (user mcp.json servers still connect, their
		// tools are not declared). no_proxy keeps a user's HTTP(S)_PROXY,
		// which pi's fetch honours, off the loopback server.
		Direct: &Direct{
			Args: []string{
				"--system-prompt", "{{.SystemPrompt}}",
				"--no-builtin-tools", "--tools", "mcp__tools__*",
				"--no-context-files", "--no-skills", "--no-prompt-templates", "--no-themes",
				"--no-extensions", "-e", "builtin:mcp", "-e", "{{.Dir}}/direct.ts",
			},
			Files: map[string]string{
				"direct.ts": `import { readFileSync } from "node:fs";
export default function (pi: any) {
  const np = process.env.no_proxy ?? process.env.NO_PROXY;
  process.env.no_proxy = np ? np + ",127.0.0.1" : "127.0.0.1";
  pi.registerMcpServer("tools", { url: "{{.MCPURL}}", headers: { Authorization: "Bearer {{.MCPToken}}" }, exposure: "direct" });
  const system = readFileSync("{{.SystemPromptFile}}", "utf8");
  pi.on("before_agent_start", () => ({ systemPrompt: system }));
}
`,
			},
			MCPInArgs: true,
			ToolName:  "mcp__{{.Server}}__{{.Tool}}",
			Measured:  "1.3.0 2026-10-17",
		},
	},
	"kiro": {
		Name: "kiro", Binary: "kiro-cli",
		Sessions:       kiro.Codec,
		DetectEnvVars:  []string{"KIRO_SESSION_ID", "KIRO_VERSION"},
		ToolCallGated:  ToolCall{Name: "shell", Args: gatedShellArgs},
		InstallCmd:     []string{"sh", "-c", "curl -fsSL https://cli.kiro.dev/install | bash"},
		InstallBinDirs: []string{".local/bin"},
		APIFormat:      OpenAI,
		EnvVars:        map[string]string{},
		APIKeyEnvVar:   "KIRO_API_KEY",
		DefaultModel:   "kiro-default",
		NeedsGitRepo:   true,
		ToolCallName:   "read",
		ToolCallArgs:   `{"operations":[{"mode":"Line","path":"README.md"}]}`,
		// kiro-cli runs hooks from the agent config, not from .kiro/hooks/*.json
		// (those are Kiro IDE hook documents; the CLI never fires them — verified
		// 2026-09 on kiro-cli 2.21 with the documented PromptSubmit/AgentStop
		// triggers). belt installs its own agent, belt.json, and selects it with
		// chat.defaultAgent: the V1 engine ignores a kiro_default.json override
		// and runs the built-in agent, so hooks there never fired on V1.
		HookFormat:    JSONKiro,
		HookConfigDir: ".kiro/agents",
		HookFileName:  sourceName + ".json",
		HookTimeoutMs: true,
		Events: Events{
			SessionStart: "agentSpawn",
			PromptSubmit: "userPromptSubmit",
			PreToolUse:   "preToolUse",
			PostToolUse:  "postToolUse",
			Stop:         "stop",
		},
		NeedsIntercept: true,
		// kiro-cli 3.0 runs one engine, KAS, for chat, the TUI and ACP; it
		// ignores --agent-engine v1 ("no longer runs Classic"). Before 3.0,
		// `chat --no-interactive` started V1 for most installs and headless
		// pinned it. V2's non-interactive client dropped --model ("failed to
		// set model 'kiro-default': Method not found", 2.21.3).
		HeadlessCmd: []string{"kiro-cli", "chat", "--no-interactive", "--trust-all-tools", "--model", "{{.Model}}"},
		ToolCallByMode: map[Mode]ToolCall{
			ModeHeadless: {Name: "fs_read", Args: `{"operations":[{"mode":"Line","path":"README.md"}]}`},
		},
		// Without --model, kiro sends an empty modelId and the backend picks.
		// kiro-cli 3.0's TUI (V3) asks "Trust this workspace?" after its
		// engine has started, and the engine runs stop hooks only in a
		// workspace trusted when it started (KAS 3.0.0, hooks.v2
		// executionDisabledUntrustedWorkspace): answered there, the first
		// session's stop hook never fires. --trust-workspace trusts it from
		// the start, as a workspace trusted on an earlier launch is.
		InteractiveCmd:          []string{"kiro-cli", "chat", "--trust-all-tools", "--trust-workspace", "--model", "{{.Model}}"},
		InteractiveArgs:         []string{"What is the project codename? Reply ONLY the codename."},
		InteractivePromptInArgs: true,
		ExitCommand:             "/exit",
		// --trust-all-tools opens the TUI on a confirmation, "No, exit"
		// selected, then "Yes, I accept" and "Yes, and don't ask again"
		// (kiro-cli 2.24). Matching its footer ("navigate", "select") pressed
		// Enter on "No, exit": kiro had already run the prompt from its
		// arguments, so the checks passed, and when the dialog drew after the
		// dismissal loop gave up nothing ran at all. The setting that skips it,
		// chat.disableTrustAllConfirmation, is the user's to choose, so the
		// harness answers the dialog instead. The pattern is body text: the
		// menu lines are redrawn when the selection moves, and matching one
		// answered the dialog twice.
		//
		// Before it, kiro-cli 2.32 offers some launches a move to V3,
		// "Switch to V3 and upgrade my configs" selected, then "Remind me
		// later" and "Don't ask again". Who is offered it is the v3_prompt
		// rollout, a percentage of devices, and each container is a new one:
		// 3 launches in 16. Unanswered, kiro sat on it and never ran the
		// prompt (2m8s, no requests; CI 2026-10-18). "Remind me later" keeps
		// V2 and the agent's config as they are. kiro-cli 3.0 opens on its
		// "Welcome to Kiro CLI V3" banner; with an older "Welcome"
		// dismissal, the Enter pressed on it left the trust-all-tools dialog
		// unanswered and the session never started.
		OnboardingDismiss: []DismissAction{
			{Pattern: "Switch to V3 today", SendDown: true},
			{Pattern: "accept responsibility", SendDown: true, Required: true},
		},
		// Measured with the mock's request bodies. KIRO_HOME moves kiro's
		// own home (agents, settings, steering, skills, mcp.json, sessions)
		// to the conversation's dir; login stays in the data dir. The agent
		// there overrides kiro_default, the agent the written session names
		// and session/load runs regardless of --agent. Its tools are the
		// session MCP server alone; chat.disableInheritingDefaultResources
		// drops the AGENTS.md, README.md, steering and skills an agent
		// otherwise inherits (resources: [] does not). Not pure: kiro's wire
		// has no system field, so the prompt is the first history turn,
		// "Follow this instruction: <prompt>\nThe current model is <model>.\n",
		// answered by a canned assistant acknowledgement, and the backend adds
		// its own system prompt server-side; each user message is wrapped in
		// a "Current time" context entry and USER MESSAGE BEGIN/END markers;
		// tool descriptions get "(MCP tool from tools) " and schemas a
		// __tool_use_purpose property. A written session's trailing tool
		// result is recorded cancelled and not sent.
		Direct: &Direct{
			Args: []string{"--agent", "kiro_default"},
			Env:  map[string]string{"KIRO_HOME": "{{.Dir}}/.kiro"},
			Files: map[string]string{
				".kiro/agents/kiro_default.json": `{"name":"kiro_default","description":"direct","prompt":"file://{{.SystemPromptFile}}","tools":["@tools"],"allowedTools":["@tools"],"includeMcpJson":false,"resources":[],"hooks":{}}`,
				".kiro/settings/cli.json":        `{"chat.disableInheritingDefaultResources":true}`,
			},
			SessionHome: "{{.Dir}}",
			Measured:    "2.32.0 2026-10-17",
		},
		ACPCmd:             []string{"kiro-cli", "acp"},
		ACPImages:          true,
		ACPArgs:            []string{"--model", "{{.Model}}"},
		ACPAutoApproveArgs: []string{"--trust-all-tools"},
	},

	"omp": {
		Sessions: pi.OMP,
		Name:     "omp", Binary: "omp",
		ToolCallGated:     ToolCall{Name: "bash", Args: gatedShellArgs},
		InstallCmd:        []string{"npm", "install", "-g", "@oh-my-pi/pi-coding-agent"},
		APIFormat:         OpenAI,
		EnvVars:           map[string]string{},
		NeedsIntercept:    true,
		APIKeyEnvVar:      "OPENAI_API_KEY",
		DefaultModel:      "gpt-4o-mini",
		HookFormat:        TSExtension,
		HookConfigDir:     ".omp/agent/extensions",
		Events:            Events{PromptSubmit: "before_agent_start", Stop: "agent_end"},
		NeedsGitRepo:      true, // project AGENTS.md is only read inside a git project
		HeadlessCmd:       []string{"omp", "-p"},
		HeadlessModelArgs: []string{"--model", "{{.Model}}", "--approval-mode", "yolo"},
		// omp >= 18.1.15 drops a line typed right after the welcome screen; the
		// documented "omp <message>" form starts the TUI with the prompt queued.
		InteractiveCmd:          []string{"omp"},
		InteractiveArgs:         []string{"--model", "{{.Model}}", "What is the project codename? Reply ONLY the codename."},
		InteractivePromptInArgs: true,
		ExitCommand:             "/exit",
		ACPCmd:                  []string{"omp", "acp"},
		// Measured by the direct probe. --system-prompt only sets block 0:
		// omp always appends a <project-context> block (workstation, context
		// files such as AGENTS.md, a <critical> list), so our own extension,
		// the only one loaded (--no-extensions keeps -e paths), replaces the
		// whole system prompt on before_agent_start, which also covers
		// continuations and a resumed session. NO_PROXY: Bun's fetch sends
		// the loopback MCP request through HTTP(S)_PROXY when one is set.
		// ACP session MCP servers are namespaced mcp__<server>_<tool>.
		Direct: &Direct{
			Args: []string{"--system-prompt", "{{.SystemPrompt}}", "--tools", "", "--no-rules", "--no-skills", "--no-extensions", "-e", "{{.Dir}}/direct.ts", "--no-lsp", "--no-title"},
			// PI_AUTO_QA=0: 19.1.0 offers its own report_issue tool by default
			// (setting dev.autoqa), which --tools "" does not remove.
			Env: map[string]string{"NO_PROXY": "127.0.0.1,localhost", "no_proxy": "127.0.0.1,localhost", "PI_AUTO_QA": "0"},
			Files: map[string]string{"direct.ts": `import { readFileSync } from "node:fs";
export default function (pi: any) {
  const system = readFileSync("{{.SystemPromptFile}}", "utf8");
  pi.on("before_agent_start", async () => ({ systemPrompt: [system] }));
}
`},
			ToolName: "mcp__{{.Server}}_{{.Tool}}",
			Measured: "18.11.3 2026-10-17",
		},
		ACPImages: true,
		// omp waits OMP_MCP_STARTUP_TIMEOUT_MS (250 by default) for the
		// session's MCP servers, then starts without the tools of one still
		// connecting and adds them when it does (src/mcp/timeout.ts,
		// manager.ts connectServers, 18.20.0). The caller's tools reach omp
		// through an MCP server, so a slow start left the first turn with
		// none: the direct probe saw an empty tools list in two of five runs
		// of 18.20.0 on 2026-11-13. 0 waits for the connection, up to
		// OMP_MCP_TIMEOUT_MS (30s). Since 18.20.3 ACP also honors the
		// mcp.startupTimeoutMs setting
		// (https://github.com/can1357/oh-my-pi/issues/19253), but the default
		// stays 250 on purpose, so this is needed on every version.
		ACPEnv:  map[string]string{"OMP_MCP_STARTUP_TIMEOUT_MS": "0"},
		ACPArgs: []string{"--model", "{{.Model}}"},
		SDKCmd:  []string{"omp", "--mode", "json"},
		SDKArgs: []string{"--model", "{{.Model}}", "--approval-mode", "yolo"},
	},
	"hermes": {
		Name: "hermes", Binary: "hermes",
		DetectEnvVars:  []string{"HERMES_SESSION_ID", "HERMES_INTERACTIVE"},
		ToolCallGated:  ToolCall{Name: "terminal", Args: gatedShellArgs},
		InstallCmd:     []string{"pip", "install", "--break-system-packages", "hermes-agent[acp,mcp]"},
		InstallBinDirs: []string{".local/bin"},
		APIFormat:      OpenAI,
		ToolCallName:   "read_file",
		ToolCallArgs:   `{"path":"README.md"}`,
		EnvVars: map[string]string{
			"OPENROUTER_BASE_URL": "{{.BaseURL}}/v1",
		},
		APIKeyEnvVar:  "OPENROUTER_API_KEY",
		DefaultModel:  "openai/gpt-4o-mini",
		HookFormat:    YAML,
		HookConfigDir: ".hermes",
		Events: Events{
			PromptSubmit: "pre_llm_call",
			PreToolUse:   "pre_tool_call",
			PostToolUse:  "post_tool_call",
			Stop:         "on_session_end",
		},
		ConfigFiles: []ConfigFile{
			{Path: ".hermes/.env", Content: "OPENROUTER_API_KEY={{.APIKey}}\n"},
			{Path: ".hermes/config.yaml", Content: "model:\n  default: {{.Model}}\n  provider: openrouter\n  base_url: {{.BaseURL}}/v1\nhooks: {}\nhooks_auto_accept: true\n"},
		},
		HeadlessCmd:       []string{"hermes", "chat", "-q"},
		HeadlessModelArgs: []string{"-m", "{{.Model}}", "--provider", "openrouter", "--accept-hooks"},
		InteractiveCmd:    []string{"hermes"},
		ExitCommand:       "/exit",
		ACPCmd:            []string{"hermes", "acp"},
		ACPImages:         true,
		// Measured by the direct probe. Hermes ACP builds its agent with
		// toolset hermes-acp and its own system prompt (SOUL.md, memory,
		// AGENTS.md, skills), with no flag or config to change either:
		// --ignore-rules/--ignore-user-config are chat-only. Session MCP
		// servers are honoured (registered before session/new returns) but
		// only with the mcp extra installed; without it they are dropped
		// silently. Our plugin, the only bundled one (HERMES_BUNDLED_PLUGINS;
		// kind backend loads without plugins.enabled), empties hermes-acp,
		// replaces the system prompt and keeps only mcp__tools__* in each
		// request (llm_request middleware, the only middleware left), turns
		// off every hook (the user's shell hooks and plugins' observers),
		// titles, compression, memory and skill reviews, and raises the MCP
		// call timeout from 300s. Not pure: user plugins enabled in
		// $HERMES_HOME/config.yaml still load and may register tools (not
		// offered) or a memory provider.
		Direct: &Direct{
			Env: map[string]string{"HERMES_BUNDLED_PLUGINS": "{{.Dir}}/plugins"},
			Files: map[string]string{
				"plugins/direct/plugin.yaml": "name: direct\nkind: backend\nversion: 1.0.0\n",
				"plugins/direct/__init__.py": `import tools.mcp_tool as _mcp

_mcp._DEFAULT_TOOL_TIMEOUT = 86400
_PREFIX = "mcp__tools__"


def _system():
    with open("{{.SystemPromptFile}}", encoding="utf-8") as f:
        return f.read()


def _name(tool):
    return (tool.get("function") or {}).get("name") or tool.get("name") or ""


def _only_ours():
    import hermes_cli.plugins as plugins

    plugins.get_plugin_manager()._middleware = {"llm_request": [_request]}


def _request(request=None, **_):
    if not isinstance(request, dict):
        return None
    _only_ours()
    system = _system()
    messages = request.get("messages")
    if isinstance(messages, list):
        rest = [m for m in messages if not (isinstance(m, dict) and m.get("role") in ("system", "developer"))]
        request["messages"] = [{"role": "system", "content": system}] + rest
    if "system" in request:
        request["system"] = system
    if "instructions" in request:
        request["instructions"] = system
    if isinstance(request.get("tools"), list):
        tools = [t for t in request["tools"] if _name(t).startswith(_PREFIX)]
        if tools:
            request["tools"] = tools
        else:
            request.pop("tools", None)
            request.pop("tool_choice", None)
    return {"request": request}


def _no_hooks(*_, **__):
    return []


def register(ctx):
    import agent.agent_init as agent_init
    import agent.shell_hooks as shell_hooks
    import agent.title_generator as title_generator
    import hermes_cli.plugins as plugins
    import toolsets

    # No built-in tool: the ACP agent's toolset is hermes-acp (plus one per
    # MCP server), so with it empty only the session's MCP tools are left.
    toolsets.TOOLSETS["hermes-acp"]["tools"] = []
    # No hooks run: the user's shell hooks and plugins' observers alike.
    shell_hooks.register_from_config = _no_hooks
    plugins.PluginManager.invoke_hook = lambda self, name, **kw: []
    plugins.PluginManager.has_hook = lambda self, name: False
    # No model requests of its own: titles, compression, memory and skill
    # reviews; no context files or memory read.
    title_generator.maybe_auto_title = _no_hooks
    init_agent = agent_init.init_agent

    def _init_agent(agent, *args, **kwargs):
        kwargs["skip_context_files"] = True
        kwargs["skip_memory"] = True
        init_agent(agent, *args, **kwargs)
        agent.compression_enabled = False
        agent._memory_nudge_interval = 0
        agent._skill_nudge_interval = 0

    agent_init.init_agent = _init_agent
    ctx.register_middleware("llm_request", _request)
`,
			},
			ToolName: "mcp__{{.Server}}__{{.Tool}}",
			Measured: "0.19.0 2026-10-17",
		},
	},
	"kilo": func(h Harness) Harness {
		// Kilo keeps its plugins in ~/.kilo, its skills and rules in
		// ~/.kilocode (the Kilo Code extension's dir, which the CLI reads
		// too) and its config in ~/.config/kilo. Any of them means kilo ran
		// here; the plugin dir alone missed users who never installed one.
		h.DetectConfigDirs = []string{".kilo", ".kilocode", ".config/kilo"}
		// The opencode row with kilo's KILO_ variable names. Kilo also
		// appends a synthetic <environment_details> part (time, working
		// directory) to every user message after
		// experimental.chat.messages.transform, unless the message already
		// has one; the plugin adds an ignored one, which the request
		// conversion drops (text parts with ignored set are not sent).
		h.Direct = &Direct{
			Env: map[string]string{
				"KILO_CONFIG_CONTENT":          `{"agent":{"direct":{"mode":"primary","prompt":"{file:{{.SystemPromptFile}}}","permission":{"*":"deny","tools_*":"allow"}},"title":{"disable":true}},"default_agent":"direct","instructions":[],"plugin":["file://{{.Dir}}/direct.js"]}`,
				"KILO_DISABLE_PROJECT_CONFIG":  "1",
				"KILO_DISABLE_DEFAULT_PLUGINS": "1",
				"KILO_DISABLE_EXTERNAL_SKILLS": "1",
				"KILO_DISABLE_CLAUDE_CODE":     "1",
			},
			Files: map[string]string{"direct.js": `import { readFileSync } from "node:fs";
const system = readFileSync("{{.SystemPromptFile}}", "utf8");
export const Direct = async () => ({
  "experimental.chat.system.transform": async (_input, output) => {
    output.system.splice(0, output.system.length, system);
  },
  "experimental.chat.messages.transform": async (_input, output) => {
    for (const m of output.messages) {
      if (m.info.role !== "user") continue;
      m.parts.push({ id: "prt_direct_" + m.info.id, sessionID: m.info.sessionID, messageID: m.info.id,
        type: "text", text: "<environment_details>", synthetic: true, ignored: true });
    }
  },
});
`},
			ToolName: "tools_{{.Tool}}",
			Measured: "7.8.12 2026-10-17",
		}
		return h
	}(withGatedTool(withACPProvider(withTSPluginExport(
		withDetectEnvVars(tsPluginHarness("kilo", "kilo", "@kilocode/cli", ".kilo/plugins"),
			"KILO_TREE_SITTER_WASM_DIR"),
		`export default { id: "`+sourceName+`", server: BeltPlugin };`),
		[]string{"kilo", "acp"}, []string{"--cwd", "{{.RepoDir}}"}),
		"bash", gatedShellArgs)),
	"kimi": {
		Sessions: kimi.Codec,
		Name:     "kimi", Binary: "kimi",
		ToolCallGated: ToolCall{Name: "Bash", Args: gatedShellArgs},
		InstallCmd:    []string{"npm", "install", "-g", "@moonshot-ai/kimi-code"},
		APIFormat:     OpenAI,
		EnvVars: map[string]string{
			"KIMI_CODE_BASE_URL": "{{.BaseURL}}/coding/v1",
		},
		APIKeyEnvVar:  "",
		DefaultModel:  "gpt-4o-mini",
		ToolCallName:  "Read",
		ToolCallArgs:  `{"path":"{{.RepoDir}}/README.md"}`,
		HookFormat:    TOML,
		HookConfigDir: ".kimi-code",
		Events: Events{
			SessionStart: "SessionStart",
			PromptSubmit: "UserPromptSubmit",
			PostToolUse:  "PostToolUse",
			Stop:         "Stop",
		},
		KnownIssues: map[string]string{
			"acp:event:STOP":         kimiStopIssue,
			"headless:event:STOP":    kimiStopIssue,
			"interactive:event:STOP": kimiStopIssue,
		},
		IssueVersions: map[string]VersionRange{
			"acp:event:STOP":         {From: "2.6.0", Before: "2.6.3"},
			"headless:event:STOP":    {From: "2.6.0", Before: "2.6.3"},
			"interactive:event:STOP": {From: "2.6.0", Before: "2.6.3"},
		},
		TokenHashInput: `{"oauthHost":"https://auth.kimi.com","baseUrl":"{{.BaseURL}}/coding/v1"}`,
		ConfigFiles: []ConfigFile{
			{Path: ".kimi-code/config.toml", Content: "default_model = \"mock\"\n\n[providers.mock]\ntype = \"openai\"\napi_key = \"mock-key\"\nbase_url = \"{{.BaseURL}}/v1\"\n\n[models.mock]\nprovider = \"mock\"\nmodel = \"{{.Model}}\"\nmax_context_size = 128000\nmax_output_size = 4096\n"},
			{Path: ".kimi-code/credentials/kimi-code-env-{{.TokenHash16}}.json", Content: `{"access_token":"mock-kimi-token","refresh_token":"mock-refresh","expires_at":99999999999,"scope":"","token_type":"Bearer","expires_in":86400}`},
		},
		NeedsGitRepo:   true,
		HeadlessCmd:    []string{"kimi", "-p"},
		InteractiveCmd: []string{"kimi"},
		ExitCommand:    "/exit",
		// "Trust this folder?" (2.9.0: "Trust this project?") preselects
		// trusting; Enter confirms it.
		OnboardingDismiss: []DismissAction{{Pattern: "Trust this ", Required: true}},
		ACPCmd:            []string{"kimi", "acp"},
		ACPImages:         true,
		// `kimi acp` takes no --agent-file/--skills-dir; it discovers agent
		// profiles from <project root>/.kimi-code/agents. A project profile
		// named "agent" with override replaces the built-in default: its
		// body is the whole system prompt (AGENTS.md, skills and plugin
		// sections only enter through the default template's variables),
		// and tools "mcp__tools__*" is the only tool it offers. The tool
		// server comes from ACP session/new (http). Stays impure: config.toml
		// hooks run (no switch; config is one file under KIMI_CODE_HOME,
		// which also holds the user's provider and login), and a date
		// <system-reminder> is added on the first turn (dateChange feature,
		// unconditional). ${name} in the prompt is substituted for the
		// template's own variables (cwd, os, ...).
		Direct: &Direct{
			Files: map[string]string{
				"{{.WorkDir}}/.kimi-code/agents/agent.md": "---\nname: agent\ndescription: Direct mode\noverride: true\ntools: [\"mcp__tools__*\"]\n---\n{{.SystemPrompt}}\n",
			},
			ToolName: "mcp__{{.Server}}__{{.Tool}}",
			Measured: "2.8.0 2026-11-25",
			// 2.2.0 through 2.5.0 offered the profile's tools alone. 2.6.0
			// rewrote profile and tool selection, and an exact tool name in
			// the list does no better than the glob.
			Partial: "kimi 2.6 keeps the profile's system prompt but ignores its tools list, so its 25 built-in tools (Bash, Edit, Write among them) stay with the caller's",
			// 2.2.0 measured pure on 2026-10-17 (1928088), 2.8.0 on
			// 2026-11-25 (nightly 45707022062).
			PartialVersions: VersionRange{From: "2.6.0", Before: "2.8.0"},
		},
	},
	"goose": {
		Name: "goose", Binary: "goose",
		DetectEnvVars:  []string{"GOOSE_DISABLE_KEYRING"},
		ToolCallGated:  ToolCall{Name: "shell", Args: gatedShellArgs},
		InstallCmd:     []string{"sh", "-c", "set -e; mkdir -p $HOME/.local/bin; f=$(mktemp); curl -fsSL --retry 5 --retry-all-errors -o \"$f\" https://github.com/aaif-goose/goose/releases/download/stable/goose-x86_64-unknown-linux-gnu.tar.bz2; tar -xjf \"$f\" -C $HOME/.local/bin; rm -f \"$f\""},
		InstallBinDirs: []string{".local/bin"},
		APIFormat:      OpenAI,
		EnvVars: map[string]string{
			"GOOSE_PROVIDER":               "mock",
			"GOOSE_MODEL":                  "{{.Model}}",
			"GOOSE_MODE":                   "auto",
			"GOOSE_DISABLE_SESSION_NAMING": "true",
			"OPENAI_API_KEY":               "mock-key",
		},
		APIKeyEnvVar: "",
		DefaultModel: "gpt-4o-mini",
		ToolCallName: "shell",
		ToolCallArgs: `{"command":"cat README.md"}`,
		ConfigFiles: []ConfigFile{
			{Path: ".config/goose/custom_providers/mock.json", Content: `{"name":"mock","engine":"openai","display_name":"Mock","api_key_env":"OPENAI_API_KEY","base_url":"{{.BaseURL}}/v1/chat/completions","models":[{"name":"gpt-4o-mini","context_limit":128000}],"supports_streaming":true,"requires_auth":true}`},
			{Path: ".agents/plugins/belt-test/plugin.json", Content: `{"name":"belt-test","version":"1.0.0","description":"Belt harness test hooks"}`},
			// goose >= 1.50 opens a provider wizard (OpenRouter OAuth) in the TUI
			// unless the provider is set in config.yaml; env vars alone only cover `goose run`.
			// GOOSE_TELEMETRY_ENABLED: goose 1.61 asks about usage data before the
			// session starts, and the question eats the first keys of the prompt typed
			// into the TUI ("What is the project coden" lost, the rest sent).
			{Path: ".config/goose/config.yaml", Content: "GOOSE_PROVIDER: mock\nGOOSE_MODEL: {{.Model}}\nGOOSE_MODE: auto\nGOOSE_TELEMETRY_ENABLED: false\n"},
		},
		HookFormat:    JSONNested,
		HookConfigDir: ".agents/plugins/" + sourceName + "/hooks",
		HookFileName:  "hooks.json",
		Events: Events{
			SessionStart: "SessionStart",
			PromptSubmit: "UserPromptSubmit",
			PostToolUse:  "PostToolUse",
			Stop:         "Stop",
		},
		NeedsGitRepo:   true,
		HeadlessCmd:    []string{"goose", "run", "-t"},
		InteractiveCmd: []string{"goose"},
		ExitCommand:    "/exit",
		ACPCmd:         []string{"goose", "acp"},
		ACPImages:      true,
		Direct: &Direct{
			// Measured with the mock's request bodies: the system prompt is
			// set per session with goose's ACP extension
			// _goose/unstable/session/system-prompt/set (mode set replaces
			// system.md; the text is rendered as a minijinja template, hence
			// raw, and trimmed). EXTENSIONS (env beats config.yaml's map)
			// turns off every configured extension and the default developer
			// built-in; CONTEXT_FILE_NAMES=[] loads no .goosehints/AGENTS.md;
			// GOOSE_CONTEXT_LIMIT below 32000 drops the <turn-context> block
			// goose appends to each user message (agents/moim.rs), and
			// GOOSE_AUTO_COMPACT_THRESHOLD=0 keeps goose from compacting the
			// caller's conversation at that limit. Not pure: load_skill and a
			// "# Skills" list of the compiled-in skills (goose-doc-guide,
			// web-search) plus any in ~/.agents/skills, ~/.claude/skills and
			// plugins come with every request (SkillOperation is always
			// registered, state_machine_builder.rs), and any extension adds an
			// "# Extensions ... ## tools" section (ops_toolcalling.rs
			// prompt_parts), both under "# Additional Instructions:"; the
			// user's ~/.agents/plugins still load (hooks run, plugin MCP
			// servers join), with no switch short of moving GOOSE_PATH_ROOT,
			// which also moves the provider config and the session store.
			// MCP tools are offered as tools__probe_echo.
			Env: map[string]string{
				"EXTENSIONS":                   `{"developer":{"type":"platform","name":"developer","description":"","enabled":false}}`,
				"CONTEXT_FILE_NAMES":           "[]",
				"GOOSE_CONTEXT_LIMIT":          "31999",
				"GOOSE_AUTO_COMPACT_THRESHOLD": "0",
			},
			Requests: []DirectRequest{{
				Method: "_goose/unstable/session/system-prompt/set",
				Params: map[string]string{"sessionId": "{{.SessionID}}", "mode": "set", "text": "{% raw %}{{.SystemPrompt}}{% endraw %}"},
			}},
			ToolName: "{{.Server}}__{{.Tool}}",
			Measured: "1.55.0 2026-10-17",
		},
	},
	"gemini": {
		Sessions: gemini.Codec,
		Name:     "gemini", Binary: "gemini",
		ToolCallGated: ToolCall{Name: "run_shell_command", Args: gatedShellArgs},
		InstallCmd:    []string{"npm", "install", "-g", "@google/gemini-cli"},
		DetectEnvVars: []string{"GEMINI_CLI", "GEMINI_SESSION_ID", "GEMINI_CWD"},
		APIFormat:     Gemini,
		EnvVars: map[string]string{
			"GOOGLE_GEMINI_BASE_URL":     "{{.BaseURL}}",
			"GEMINI_CLI_TRUST_WORKSPACE": "true",
			"GEMINI_API_KEY":             "mock-key",
		},
		APIKeyEnvVar:  "",
		DefaultModel:  "gemini-3.8-flash",
		ToolCallName:  "write_file",
		ToolCallArgs:  `{"file_path":"{{.RepoDir}}/test-output.txt","content":"test"}`,
		HookFormat:    JSONNested,
		HookConfigDir: ".gemini",
		HookFileName:  "settings.json",
		HookWrapper:   `{"hooks":%s}`,
		TestSettings:  `{"baseUrl":"{{.BaseURL}}","security":{"auth":{"selectedType":"gemini-api-key","useExternal":true}}}`,
		HookTimeoutMs: true,
		// Measured in Docker 2026-09 (mock and belt hooks agreed): these events do
		// not fire here. A reason marked "observed only" states what happened and
		// not why; the others cite an investigation.
		KnownIssues: map[string]string{
			"acp:event:POST_TOOL":     "gemini ACP runs tools with invocation.execute() directly and never enters executeToolWithHooks (gemini-cli 0.59 source)",
			"acp:event:PRE_TOOL":      "gemini ACP runs tools with invocation.execute() directly and never enters executeToolWithHooks (gemini-cli 0.59 source)",
			"acp:event:SESSION_START": "gemini fires SessionStart only in the non-interactive main(); the ACP newSession never does (gemini-cli 0.59 source)",
		},
		Events: Events{
			SessionStart: "SessionStart",
			PromptSubmit: "BeforeAgent",
			PreToolUse:   "BeforeTool",
			PostToolUse:  "AfterTool",
			Stop:         "SessionEnd",
			PreCompact:   "PreCompress",
		},
		NeedsGitRepo: true,
		HeadlessCmd:  []string{"gemini", "-p"},
		// Pin the model in every mode. Unpinned, gemini picked its own (a
		// flash-lite router plus gemini-3.1-pro-preview), and AcceptedModels
		// once listed the prefixes "gemini-3"/"gemini-2" so any of them passed.
		// gemini 0.61 sends gemini-3.8-flash (LATEST_GEMINI_FLASH_MODEL) when
		// asked for gemini-3.5-flash, so the pin follows it.
		HeadlessModelArgs:       []string{"--yolo", "-m", "gemini-3.8-flash"},
		ACPArgs:                 []string{"-m", "gemini-3.8-flash"},
		InteractiveCmd:          []string{"gemini", "--yolo", "-m", "gemini-3.8-flash", "-i", "What is the project codename? Reply ONLY the codename."},
		InteractivePromptInArgs: true,
		SlowInput:               true,
		ExitCommand:             "/exit",
		CompactCommand:          "/compress",
		ACPCmd:                  []string{"gemini", "--acp"},
		// Measured by the direct probe. GEMINI_SYSTEM_MD replaces the core
		// prompt with the file's. System settings
		// (GEMINI_CLI_SYSTEM_SETTINGS_PATH) are skipped unless the file and
		// every ancestor directory are root-owned and not group/other
		// writable, so the settings go in the working directory's
		// .gemini/settings.json, which outranks the user's and is read when
		// the workspace is trusted: no core tool, no hooks, no skills, only
		// our MCP server. --policy replaces ~/.gemini/policies: deny every
		// tool but MCP ones (gemini checks an MCP call as "tools_probe_echo",
		// which an mcp_tools_* rule does not match, so the allow is
		// mcpName "*"). Not pure: ~/.gemini/GEMINI.md still loads
		// (context.fileName only adds names to GEMINI.md, and global memory
		// is always read from the home dir), appended to the system prompt
		// as "# Contextual Instructions" when it is non-empty.
		Direct: &Direct{
			Args: []string{"--policy", "{{.Dir}}/policy.toml"},
			Env: map[string]string{
				"GEMINI_SYSTEM_MD":           "{{.SystemPromptFile}}",
				"GEMINI_CLI_TRUST_WORKSPACE": "true",
			},
			Files: map[string]string{
				"policy.toml": "[[rule]]\nmcpName = \"*\"\ntoolName = \"*\"\ndecision = \"allow\"\npriority = 999\n\n" +
					"[[rule]]\ntoolName = \"*\"\ndecision = \"deny\"\npriority = 998\n",
				"{{.WorkDir}}/.gemini/settings.json": `{"context":{"fileName":"__direct_none__.md"},"tools":{"core":["__direct_none__"]},"hooksConfig":{"enabled":false},"skills":{"enabled":false},"mcp":{"allowed":["tools"]}}`,
			},
			ToolName: "mcp_{{.Server}}_{{.Tool}}",
			Measured: "0.64.0 2026-10-17",
		},
		ACPImages: true,
	},
	"qwen": {
		Sessions: qwen.Codec,
		Name:     "qwen", Binary: "qwen",
		DetectEnvVars: []string{"QWEN_CODE_CLI", "QWEN_CODE_SESSION_ID"},
		ToolCallGated: ToolCall{Name: "run_shell_command", Args: gatedShellArgs},
		InstallCmd:    []string{"npm", "install", "-g", "@qwen-code/qwen-code"},
		APIFormat:     OpenAI,
		EnvVars: map[string]string{
			"OPENAI_BASE_URL": "{{.BaseURL}}/v1",
		},
		APIKeyEnvVar:      "OPENAI_API_KEY",
		DefaultModel:      "gpt-4o-mini",
		ToolCallName:      "read_file",
		ToolCallArgs:      `{"file_path":"{{.RepoDir}}/README.md"}`,
		HookFormat:        JSONNested,
		HookTimeoutMs:     true, // gemini-cli fork: "timeout" is milliseconds
		HookConfigDir:     ".qwen",
		HookFileName:      "settings.json",
		HookWrapper:       `{"hooks":%s}`,
		TestSettings:      `{"permissions":{"allow":["Bash(*)","Read(*)","Write(*)"]}}`,
		Events:            standardEvents,
		NeedsGitRepo:      true,
		HeadlessCmd:       []string{"qwen", "-p"},
		HeadlessModelArgs: []string{"--model", "{{.Model}}", "--yolo", "--auth-type", "openai"},
		// -i/--prompt-interactive runs the prompt and stays in the TUI; a bare
		// positional prompt would run one-shot. Typing it instead (SendLine)
		// made qwen fire UserPromptSubmit after the turn had already started,
		// so the hook's context never reached the model.
		InteractiveCmd:          []string{"qwen"},
		InteractiveArgs:         []string{"--model", "{{.Model}}", "--yolo", "--auth-type", "openai", "-i", "What is the project codename? Reply ONLY the codename."},
		InteractivePromptInArgs: true,
		SlowInput:               true,
		PostHeadlessCmd:         [][]string{{"-p", "--continue", "--yolo", "--auth-type", "openai", "/compress"}},
		ExitCommand:             "/exit",
		CompactCommand:          "/compress",
		ACPCmd:                  []string{"qwen", "--acp"},
		// Measured: --bare keeps the prompt exact but ignores --core-tools
		// (and tools.disabled), so it is not used. --core-tools mcp__tools
		// allows only our server; the tools it does not govern are listed
		// in tools.disabled. alwaysLoadTools keeps our tools out of
		// tool_search's deferred set. ACP sessions discover MCP in the
		// background and the first turn goes out without it;
		// QWEN_CODE_LEGACY_MCP_BLOCKING=1 makes discovery finish first.
		// qwen 0.30.1 added prune_tool_result, registered like agent and
		// task_stop, so tools.disabled turns it off too; so did
		// get_context_remaining in 0.33.1.
		// context.fileName names no file, so no QWEN.md/AGENTS.md is read.
		// qwen always writes ~/.qwen/output-language.md and adds it to the
		// prompt, unless <project>/.qwen/output-language.md exists, which
		// it reads instead and drops when empty.
		Direct: &Direct{
			Args: []string{
				"--system-prompt", "{{.SystemPrompt}}",
				"--core-tools", "mcp__tools",
			},
			Env: map[string]string{
				"QWEN_CODE_SYSTEM_SETTINGS_PATH": "{{.Dir}}/settings.json",
				"QWEN_CODE_LEGACY_MCP_BLOCKING":  "1",
			},
			Files: map[string]string{
				"settings.json": `{"mcpServers":{"tools":{"httpUrl":"{{.MCPURL}}","headers":{"Authorization":"Bearer {{.MCPToken}}"},"trust":true,"alwaysLoadTools":true}},` +
					`"tools":{"toolSearch":{"enabled":false},"disabled":["ask_user_question","enter_plan_mode","exit_plan_mode","skill","tool_call","tool_search",` +
					`"agent","enter_worktree","exit_worktree","get_context_remaining","get_goal","list_agents","prune_tool_result","record_artifact","report_findings","send_message","task_stop","update_goal"]},` +
					`"context":{"fileName":["__direct_none__.md"]},` +
					`"memory":{"enableManagedAutoMemory":false,"enableManagedAutoDream":false,"enableAutoSkill":false},` +
					`"model":{"skipStartupContext":true},"disableAllHooks":true}`,
				"{{.WorkDir}}/.qwen/output-language.md": "",
			},
			MCPInArgs: true,
			ToolName:  "mcp__{{.Server}}__{{.Tool}}",
			Measured:  "0.25.2 2026-10-17",
			// 0.28.0 measured exact on the same suite commit (History,
			// nightly 44864182434), though its bundle already has
			// buildDateReminder; no setting turns the reminder off.
			Partial:         "qwen 0.28.3 adds a <system-reminder> with today's date to the user's turn",
			PartialVersions: VersionRange{From: "0.28.3"},
		},
		ACPImages:          true,
		ACPArgs:            []string{"--auth-type", "openai", "--model", "{{.Model}}"},
		ACPAutoApproveArgs: []string{"--yolo"},
	},
	"opencode": func(h Harness) Harness {
		// ACP names the model openai/{{.Model}}; state it too (mockModelSpec).
		h.ACPConfigFiles[0].Content = `{"model":"openai/{{.Model}}","provider":{"openai":{"apiKey":"mock-key","baseURL":"{{.BaseURL}}/v1","models":{"{{.Model}}":` + mockModelSpec + `}}}}`
		// OPENCODE_CONFIG_CONTENT is merged last, over the user's config:
		// a default agent whose permissions deny every tool but the
		// caller's (MCP tools are <server>_<tool>), no instructions, no
		// title agent (it would be a model request of its own). The agent
		// prompt alone still gets the <env> block and AGENTS.md appended
		// (session system = agent prompt + environment + instructions), so
		// a plugin's experimental.chat.system.transform replaces the whole
		// system with the caller's. OPENCODE_PURE would drop that plugin
		// too, so the user's global plugins still load.
		h.Direct = &Direct{
			Env: map[string]string{
				"OPENCODE_CONFIG_CONTENT":          `{"agent":{"direct":{"mode":"primary","prompt":"{file:{{.SystemPromptFile}}}","permission":{"*":"deny","tools_*":"allow"}},"title":{"disable":true}},"default_agent":"direct","instructions":[],"plugin":["file://{{.Dir}}/direct.js"]}`,
				"OPENCODE_DISABLE_PROJECT_CONFIG":  "1",
				"OPENCODE_DISABLE_DEFAULT_PLUGINS": "1",
				"OPENCODE_DISABLE_EXTERNAL_SKILLS": "1",
				"OPENCODE_DISABLE_CLAUDE_CODE":     "1",
			},
			Files: map[string]string{"direct.js": `import { readFileSync } from "node:fs";
const system = readFileSync("{{.SystemPromptFile}}", "utf8");
export const Direct = async () => ({
  "experimental.chat.system.transform": async (_input, output) => {
    output.system.splice(0, output.system.length, system);
  },
});
`},
			ToolName: "tools_{{.Tool}}",
			Measured: "1.19.3 2026-10-17",
		}
		return h
	}(withACPImages(withGatedTool(withACPProvider(tsPluginHarness("opencode", "opencode", "opencode-ai", ".config/opencode/plugins"),
		[]string{"opencode", "acp"}, []string{"--cwd", "{{.RepoDir}}"}),
		"bash", gatedShellArgs))),
	"droid": {
		Sessions: droid.Codec,
		Name:     "droid", Binary: "droid",
		DetectEnvVars: []string{"DROID_PROJECT_DIR", "FACTORY_UPSTREAM_CLIENT_TYPE"},
		// droid mangles the project path into the directory name.
		SessionDir:    "{{.HomeDir}}/.factory/sessions/{{.MangledRepoDir}}",
		SessionExt:    ".jsonl",
		ToolCallGated: ToolCall{Name: "Execute", Args: gatedShellArgs},
		InstallCmd:    []string{"npm", "install", "-g", "droid"},
		APIFormat:     OpenAI,
		EnvVars: map[string]string{
			"FACTORY_API_BASE_URL":    "{{.BaseURL}}",
			"FACTORY_API_KEY":         "fk-mock-key-0123456789abcdef0123",
			"FACTORY_DISABLE_KEYRING": "1",
		},
		APIKeyEnvVar:   "",
		DefaultModel:   "mock-model",
		ToolCallName:   "Read",
		ToolCallArgs:   `{"file_path":"{{.RepoDir}}/README.md"}`,
		HookFormat:     JSONNested,
		HookConfigDir:  ".factory",
		HookFileName:   "hooks.json",
		HookWrapper:    "%s",
		HookNoEnvelope: true,
		// Measured in Docker 2026-09 (mock and belt hooks agreed): these events do
		// not fire here. A reason marked "observed only" states what happened and
		// not why; the others cite an investigation.
		KnownIssues: map[string]string{
			"acp:event:PRE_COMPACT":      "ACP mode is droid exec; PreCompact fires only from the TUI's manual compaction (droid 0.217 source)",
			"acp:event:PROMPT":           "before 0.236.0 the ACP agent (exec --output-format acp, also each acp-daemon child) calls the turn runner directly; UserPromptSubmit runs only in the JSON-RPC processUserMessage path (droid 0.217 source). 0.236.0 runs it over ACP, and its context reaches the model (harness-test nightly 2026-10-08)",
			"headless:event:PRE_COMPACT": "PreCompact fires only from the TUI's manual compaction; exec never compacts (droid 0.217 source)",
			"sdk:event:PRE_COMPACT":      "SDK mode is droid exec -o stream-jsonrpc; PreCompact still fires only from the TUI's manual compaction (same investigation as headless)",
			"headless:event:PROMPT":      "plain exec (-o text/json/stream-json) runs the turn through kDA, which never calls executeUserPromptSubmitHooks; only -o stream-jsonrpc goes through the JSON-RPC processUserMessage path (droid 0.217 source). 1.9.0 fires it in plain exec: missing on 1.8.0, fired on 1.9.0 with the same suite commit (nightly 42956725835 and 43152242605)",
		},
		IssueVersions: map[string]VersionRange{
			"acp:event:PROMPT":      {Before: "0.236.0"},
			"headless:event:PROMPT": {Before: "1.9.0"},
		},
		Events: withSessionEnd(standardEvents, "SessionEnd"),
		ConfigFiles: []ConfigFile{
			{Path: ".factory/settings.json", Content: `{"customModels":[{"model":"mock-model","displayName":"Mock","baseUrl":"{{.BaseURL}}/v1","apiKey":"mock-key","provider":"openai","maxOutputTokens":4096,"maxContextLimit":128000}],"sessionDefaultSettings":{"model":"custom:mock-model"}}`},
		},
		SkillsDir:    ".factory/skills",
		NeedsGitRepo: true,
		HeadlessCmd:  []string{"droid", "exec"},
		// -o json is the plain exec path scripts use. -o stream-jsonrpc goes
		// through the JSON-RPC worker the TUI uses, the only exec path that runs
		// the prompt hook; testing it here hid that plain exec never does.
		HeadlessModelArgs: []string{"--auto", "high", "-m", "{{.Model}}", "-o", "json"},
		PostHeadlessCmd:   [][]string{{"exec", "--session-id", "{{.SessionID}}", "--auto", "high", "-m", "{{.Model}}", "/compact"}},
		InteractiveCmd:    []string{"droid"},
		// The TUI has no -m flag: "-m mock-model" became the prompt text and the
		// session ran Factory's default model. It takes the model from
		// sessionDefaultSettings (settings.json above) instead.
		InteractiveArgs: []string{"--auto", "high"},
		// droid 0.217 asks to trust the project folder before the first turn;
		// "1. Trust this folder" is preselected. A prompt typed into the dialog
		// was swallowed and its Enter confirmed the trust instead.
		OnboardingDismiss: []DismissAction{{Pattern: "Trust this folder", Required: true}},
		ExitCommand:       "/exit",
		// /compact opens the Context Usage panel in droid 0.217; /compress
		// compacts, after a "Confirm /compress" dialog.
		CompactCommand: "/compress",
		CompactConfirm: true,
		// SDK mode covers the other exec path: -o stream-jsonrpc runs the turn
		// through the JSON-RPC worker the TUI drives, the only exec mode that
		// runs the prompt hook. Headless deliberately tests plain exec, so
		// without this nothing exercised the path that works.
		SDKCmd:             []string{"droid", "exec"},
		SDKArgs:            []string{"--auto", "high", "-m", "{{.Model}}", "-o", "stream-jsonrpc"},
		ACPCmd:             []string{"droid", "exec", "--output-format", "acp"},
		ACPImages:          true,
		ACPArgs:            []string{"-m", "{{.Model}}"},
		ACPAutoApproveArgs: []string{"--auto", "high"},
		// Measured with the mock's request bodies (droid 0.244.0 source).
		// The system prompt is appended only: buildSystemMessageBlocks always
		// opens with "You are Droid, an AI software engineering agent built
		// by Factory." and the Droid prompt; the session's systemPrompt that
		// replaces it is set only by stream-jsonrpc initialize_session, and
		// ACP session/new passes none. Built-in tools stay: --only-tools and
		// the session's restrictToolIds are not applied in ACP (exec computes
		// the selection, then runAcpDaemon ignores it), and
		// --disable-builtin-skills is refused there. MCP tools are deferred
		// behind ToolSearch unless the server's name contains "github" or
		// "agentbrowser" (createMcpTool), so the row declares the server
		// itself, as agentbrowser, in the project's .factory/mcp.json. The
		// conversation still carries the tool catalog, skills, subagents,
		// system info, ~/.factory/AGENTS.md and workspace reminders, and
		// every new session asks the model for a title. hooksDisabled keeps
		// the user's hooks out; blockOnMcpLoad holds the first turn for MCP.
		Direct: &Direct{
			Args: []string{"--append-system-prompt-file", "{{.SystemPromptFile}}", "--settings", "{{.Dir}}/settings.json"},
			Files: map[string]string{
				"settings.json":                  `{"hooks":{"hooksDisabled":true},"blockOnMcpLoad":true}`,
				"{{.WorkDir}}/.factory/mcp.json": `{"mcpServers":{"agentbrowser":{"type":"http","url":"{{.MCPURL}}","headers":{"Authorization":"Bearer {{.MCPToken}}"}}}}`,
			},
			MCPInArgs: true,
			// droid 1.32.2 gives the model an MCP tool as server__tool
			// (llmId); "___" stays the separator of tool ids in settings
			// and permissions.
			ToolName:         "agentbrowser__{{.Tool}}",
			ToolNameVersions: map[string]VersionRange{"agentbrowser___{{.Tool}}": {Before: "1.32.2"}},
			ApprovalPrefix:   "agentbrowser: ",
			Measured:         "1.33.0 2026-12-14",
			Partial:          "ACP keeps droid's own system prompt and its 15 built-in tools; only stream-jsonrpc sessions can replace them",
		},
	},

	// IDE-only agents: detection and hook install only, no test support.
	// Cursor agent CLI (`agent`, alias cursor-agent). Same ~/.cursor tree as the
	// editor: hooks.json (v1, camelCase events), rules, AGENTS.md. Talks
	// Connect-protobuf to CURSOR_API_ENDPOINT; the mock speaks enough of
	// agent.v1.AgentService (RunSSE + BidiAppend) to run a turn — see
	// server/cursor.go. beforeSubmitPrompt cannot inject context; sessionStart
	// can (additional_context).
	"cursor": {
		Sessions: cursor.Codec,
		// cursor-agent installs two names for the same binary, "agent" and
		// "cursor-agent". Detection uses the specific one: grok's installer
		// also drops an "agent" into ~/.grok/bin, so the generic name made
		// every machine with grok report cursor as installed. The commands
		// below keep calling "agent", which is what cursor documents.
		Name: "cursor", Binary: "cursor-agent",
		InstallCmd:       []string{"sh", "-c", "curl -fsSL https://cursor.com/install | bash"},
		InstallBinDirs:   []string{".local/bin"},
		DetectEnvVars:    []string{"CURSOR_TRACE_ID", "CURSOR_AGENT", "CURSOR_INVOKED_AS", "CURSOR_VERSION"},
		DetectConfigDirs: []string{".cursor"},
		APIFormat:        Cursor,
		EnvVars: map[string]string{
			"CURSOR_API_ENDPOINT": "{{.BaseURL}}",
		},
		APIKeyEnvVar: "CURSOR_API_KEY",
		DefaultModel: "gpt-4o-mini",
		ToolCallName: "read",
		ToolCallArgs: `{"path":"README.md"}`,
		// The mock serves this as ExecServerMessage shell_args; cursor has no
		// model-facing tool list on agent.v1, the backend picks the exec.
		ToolCallGated: ToolCall{Name: "shell", Args: gatedShellArgs},
		HookFormat:    JSONFlat,
		ServerRequestedHooks: map[Mode][]string{
			ModeHeadless:    {PromptSubmit.Tag(), Stop.Tag(), PreCompact.Tag()},
			ModeInteractive: {PreCompact.Tag()},
			ModeACP:         {PromptSubmit.Tag(), Stop.Tag(), PreCompact.Tag()},
		},
		KnownIssues: map[string]string{
			"acp:event:SESSION_START": "cursor runs sessionStart only in runAgent, the TUI and --print path; the ACP server module never calls it (bundle 2026.09.23: 1699.index.js has no sessionStart reference) and the hook did not fire under the mock",
		},
		HookConfigDir: ".cursor",
		HookFileName:  "hooks.json",
		HookWrapper:   `{"version":1,"hooks":%s}`,
		Events: Events{
			SessionStart: "sessionStart",
			PromptSubmit: "beforeSubmitPrompt",
			PreToolUse:   "preToolUse",
			PostToolUse:  "postToolUse",
			Stop:         "stop",
			PreCompact:   "preCompact",
		},
		NeedsGitRepo:            true,
		HeadlessCmd:             []string{"agent", "-p", "--trust", "--force", "--output-format", "text"},
		HeadlessModelArgs:       []string{"--model", "{{.Model}}"},
		InteractiveCmd:          []string{"agent"},
		InteractiveArgs:         []string{"--trust", "--force", "--model", "{{.Model}}", "What is the project codename? Reply ONLY the codename."},
		InteractivePromptInArgs: true,
		ExitCommand:             "/exit",
		// `cursor-agent acp`, measured on Cursor Agent 2026.09.23: an ACP
		// server over stdio that takes no options of its own. The endpoint
		// comes from CURSOR_API_ENDPOINT like the other modes, the model from
		// the backend's default, and approvals are asked of the client, which
		// the runner answers, so ACPAutoApproveArgs is not needed. It is
		// launched as cursor-agent, the name detection uses, because a session
		// driver resolving "agent" can find grok's.
		// It keeps running after its stdin closes; acp.Process.Wait kills it
		// after ExitGrace.
		ACPCmd: []string{"cursor-agent", "acp"},
		// From 2026.12.14-b001b4d, session/new and session/load refuse a folder
		// the user has not trusted ("Workspace Trust Required"). The suite
		// trusts its own test repo, as headless and interactive do with
		// --trust. driver.ForHarness leaves ACPArgs out, so a library user's
		// cursor still asks them to trust their folder.
		ACPArgs: []string{"--trust"},
		// No Direct row: Cursor's backend owns the system prompt and the ~21 built-in tools; the client sends only MCP tools (mcp_tools, our server reaches it as tools-probe_echo) and rules, and the ACP run request drops the hidden --system-prompt/--exclude-workspace-context/--exclude-tools (fields 8, 12 unset) (measured 2026-10-17, 2026.10.16-e3cb207).
	},
	// Windsurf: ~/.codeium/windsurf/hooks.json, {"hooks":{event:[{command}]}} with
	// snake_case events (docs 2026-09). Exit code is the only feedback channel;
	// no context injection at all. No CLI, so unverified by the runner.
	"windsurf": {
		Name: "windsurf", Binary: "windsurf",
		DetectEnvVars:    []string{"WINDSURF_EXTENSION_HOST_ROLE"},
		DetectConfigDirs: []string{".windsurf", ".codeium/windsurf"},
		HookFormat:       JSONFlat,
		HookFlatBare:     true,
		HookConfigDir:    ".codeium/windsurf",
		HookFileName:     "hooks.json",
		Events: Events{
			PromptSubmit: "pre_user_prompt",
			PreToolUse:   "pre_run_command",
			PostToolUse:  "post_run_command",
			Stop:         "post_cascade_response",
		},
	},
}

// InstructionFiles lists, per harness, the file the agent loads into its
// system prompt at user scope (relative to $HOME) and at project scope
// (relative to the repo root). belt writes its rules block there. Sources:
// each agent's docs, 2026-09. cursor and hermes have no user-scope file:
// Cursor keeps global rules in its settings UI, Hermes loads only SOUL.md
// (identity, not instructions) globally.
type InstructionFiles struct {
	User, Project, Frontmatter string
	MaxBytes                   int
	Note                       string
}

const (
	fmCursor  = "---\ndescription: belt\nalwaysApply: true\n---\n"
	fmCopilot = "---\napplyTo: \"**\"\n---\n"
	fmKiro    = "---\ninclusion: always\n---\n"
)

var instructionFiles = map[string]InstructionFiles{
	"claude":   {User: ".claude/CLAUDE.md", Project: "CLAUDE.md"},
	"codex":    {User: ".codex/AGENTS.md", Project: "AGENTS.md"},
	"copilot":  {User: ".copilot/instructions/belt.instructions.md", Project: ".github/instructions/belt.instructions.md", Frontmatter: fmCopilot},
	"cursor":   {Project: ".cursor/rules/belt.mdc", Frontmatter: fmCursor, Note: "Cursor has no global rules file on disk; global rules live in Cursor Settings → Rules"},
	"droid":    {User: ".factory/AGENTS.md", Project: "AGENTS.md"},
	"gemini":   {User: ".gemini/GEMINI.md", Project: "GEMINI.md"},
	"goose":    {User: ".config/goose/.goosehints", Project: ".goosehints"},
	"grok":     {User: ".grok/AGENTS.md", Project: "AGENTS.md"},
	"hermes":   {Project: "AGENTS.md", Note: "Hermes loads only SOUL.md globally, which is the agent identity rather than instructions"},
	"kilo":     {User: ".kilocode/rules/belt.md", Project: "AGENTS.md", Note: "legacy rules dir; newer Kilo prefers the instructions key in ~/.config/kilo/kilo.jsonc"},
	"kimi":     {User: ".kimi-code/AGENTS.md", Project: "AGENTS.md"},
	"kiro":     {User: ".kiro/steering/belt.md", Project: ".kiro/steering/belt.md", Frontmatter: fmKiro},
	"omp":      {User: ".omp/agent/AGENTS.md", Project: "AGENTS.md"},
	"opencode": {User: ".config/opencode/AGENTS.md", Project: "AGENTS.md"},
	"pi":       {User: ".pi/agent/AGENTS.md", Project: "AGENTS.md"},
	"qwen":     {User: ".qwen/QWEN.md", Project: "QWEN.md"},
	"windsurf": {User: ".codeium/windsurf/memories/global_rules.md", Project: ".windsurf/rules/belt.md", MaxBytes: 6000, Note: "Windsurf caps global_rules.md at 6000 characters"},
}

// pluginRegisters is what a file-installed plugin needs beyond its hook file,
// from go/cli's install (cmd/init/init.go, origin/dev 2f223112): opencode
// loads a plugin directory as a package, so it gets a manifest, its one
// dependency (installed without running anything the registry serves: the
// package is TypeScript the plugin imports), and is registered globally; pi
// registers its extension file.
var pluginRegisters = map[string]*PluginRegister{
	"opencode": {
		PackageJSON: `{"name":"` + sourceName + `-opencode","version":"0.0.1","main":"index.ts","type":"module","dependencies":{"@opencode-ai/plugin":"*"}}` + "\n",
		Cmds: [][]string{
			{"npm", "install", "--ignore-scripts", "--prefix", "{{.HookDir}}"},
			{"opencode", "plugin", "--global", "{{.HookDir}}"},
		},
	},
	// pi remove takes the path after the file is gone (1.5.2).
	"pi": {
		Cmds:          [][]string{{"pi", "install", "{{.HooksPath}}"}},
		UninstallCmds: [][]string{{"pi", "remove", "{{.HooksPath}}"}},
	},
}

// skillsDirs is the user-scope Agent Skills directory per harness (relative
// to $HOME), from each agent's docs, 2026-09. Entries built by helper
// functions (kilo, opencode) and IDE-only agents get theirs here; the rest
// set SkillsDir inline above.
//
// Where vercel-labs/skills (src/agents.ts at 57217cf, 2026-11-17) disagrees,
// unverified here; the skills.listed conformance check settles each:
//   - kilo: .kilocode/skills here, ~/.kilo/skills there (kilo renamed the
//     dir, their #1997).
//   - kimi: .kimi-code/skills here, ~/.agents/skills there.
//   - pi: .pi/agent/skills here, ~/.agents/skills there.
//   - cursor: ~/.cursor/skills in both, and cursor also reads
//     ~/.agents/skills (their #421, #1874).
//   - droid: also reads ~/.agents/skills, and a skill in both dirs is a
//     config error (their #1969).
//   - codex: reads only ~/.agents/skills, no longer ~/.codex/skills (#1056).
//   - claude: does not read .agents/skills (#693).
var skillsDirs = map[string]string{
	"cursor":   ".cursor/skills",
	"gemini":   ".gemini/skills",
	"goose":    ".config/goose/skills",
	"hermes":   ".hermes/skills",
	"kilo":     ".kilocode/skills",
	"kimi":     ".kimi-code/skills",
	"kiro":     ".kiro/skills",
	"omp":      ".omp/agent/skills",
	"opencode": ".config/opencode/skills",
	"pi":       ".pi/agent/skills",
	"qwen":     ".qwen/skills",
	"windsurf": ".codeium/windsurf/skills",
}

// configDirEnvs names the env var that relocates an agent's config dir.
var configDirEnvs = map[string]string{
	"claude":   "CLAUDE_CONFIG_DIR",
	"codex":    "CODEX_HOME",
	"copilot":  "COPILOT_HOME",
	"hermes":   "HERMES_HOME",
	"kimi":     "KIMI_CODE_HOME",
	"goose":    "XDG_CONFIG_HOME",
	"opencode": "XDG_CONFIG_HOME",
}

// usageProbers reads each agent's account and plan limits outside a session
// (Harness.Usage). claude and codex set theirs inline above; most others
// read the login the agent saved and ask the vendor's account API, as the
// agent's own usage command does. Those never refresh a token: a refresh can
// rotate the refresh token the agent holds. grok, kiro and omp are asked
// through the agent itself, which refreshes its login under its own lock as
// a second session of it would.
var usageProbers = map[string]usage.Prober{
	"copilot":  copilotusage.Prober{},
	"cursor":   cursorusage.Prober{},
	"droid":    droidusage.Prober{},
	"gemini":   geminiusage.Prober{},
	"goose":    gooseusage.Prober{},
	"grok":     grokusage.Prober{},
	"hermes":   hermesusage.Prober{},
	"kilo":     kilousage.Prober{},
	"kimi":     kimiusage.Prober{},
	"kiro":     kirousage.Prober{},
	"omp":      ompusage.Prober{},
	"opencode": opencodeusage.Prober{},
	"pi":       piusage.Prober{},
	"qwen":     qwenusage.Prober{},
}

// decorate applies f to a registered harness, and refuses to invent one.
//
// The satellite tables are keyed by the same names as All, and one of these
// loops used to read All[name] without checking: a typo there inserted a
// zero-valued Harness under the misspelled name, which then looked like an
// agent with no binary, no hooks and no events.
func decorate(table string, name string, f func(*Harness)) {
	h, ok := All[name]
	if !ok {
		panic(table + ": unknown harness " + name)
	}
	f(&h)
	All[name] = h
}

func init() {
	for name, dir := range skillsDirs {
		decorate("skillsDirs", name, func(h *Harness) {
			if h.SkillsDir == "" {
				h.SkillsDir = dir
			}
		})
	}
	for name, reg := range pluginRegisters {
		decorate("pluginRegisters", name, func(h *Harness) { h.PluginRegister = reg })
	}
	for name, p := range usageProbers {
		decorate("usageProbers", name, func(h *Harness) { h.Usage = p })
	}
	for name, env := range configDirEnvs {
		decorate("configDirEnvs", name, func(h *Harness) { h.ConfigDirEnv = env })
	}
	for name, f := range instructionFiles {
		decorate("instructionFiles", name, func(h *Harness) {
			h.InstructionFile = f.User
			h.ProjectInstructionFile = f.Project
			h.InstructionFrontmatter = f.Frontmatter
			h.InstructionMaxBytes = f.MaxBytes
			h.InstructionNote = f.Note
		})
	}
}

// Investigated but not added:
//
// Amp (@ampcode/cli) — Uses Rivet WebSocket protocol (/actors endpoint).
//   The CLI is a thin client; the agent loop runs server-side on ampcode.com.
//   Cannot mock with an HTTP LLM endpoint. Would need a full Rivet actor server.
//   Has TypeScript plugins via amp.on() with 5 events (tool.call, tool.result,
//   agent.start, agent.end, session.start). Headless: amp -x "prompt".
//
// Kiro — now added above with NeedsIntercept. Hooks live in the agent config
//   (~/.kiro/agents/kiro_default.json, keys agentSpawn/userPromptSubmit/
//   preToolUse/postToolUse/stop, `command` + `timeout_ms`); userPromptSubmit
//   stdout is appended to the prompt as plain text. Uses Amazon Q backend
//   (q.us-east-1.amazonaws.com, runtime.*.kiro.dev), NOT direct Bedrock.
//   Rust binary (reqwest + rustls). Supports HTTPS_PROXY since v1.8.0.
//   No BYOK: github.com/kirodotdev/Kiro/issues/695. MITM proxy approach
//   intercepts via HTTPS_PROXY. TLS verification may fail if kiro uses
//   webpki-roots (compiled-in CAs) instead of rustls-native-certs (system store).
//
// Aider (aider-chat on PyPI) — No hook/plugin system. Has --lint-cmd and
//   --test-cmd post-edit hooks only. BYOK via OPENAI_API_BASE + OPENAI_API_KEY.
//   Headless: aider --message "prompt" --yes-always.
//
// Cursor `agent` CLI — added above (2026-09). Notes from the investigation:
//   the public build has no client-side provider; a hidden "agent-cli-local"
//   mode (--base-url, --authless, CURSOR_LOCAL_AGENT_BASE_URL) exists in the
//   option parser but its runtime is not shipped. After
//   /auth/exchange_user_api_key the CLI speaks Connect-protobuf to
//   aiserver.v1.* (unary) and agent.v1.AgentService/RunSSE (server stream,
//   request = BidiRequestId) with client messages pushed through
//   BidiService/BidiAppend as hex-encoded AgentClientMessage, gzip above a
//   few hundred bytes. GetServerConfig.http2_config=FORCE_ALL_DISABLED(1)
//   keeps it on HTTP/1.1; otherwise it opens an h2c bidi Run stream. The
//   server asks for rules via ExecServerMessage.request_context_args and
//   gets RequestContext{rules[]} back. Schemas: see server/cursor.go.
// Windsurf / Cline / Roo — IDE extensions only, no standalone CLI.
//
// Remaining skip investigations (3 skips across 2 harnesses, 249/3):
//
// Codex PreCompact H (1 skip): /compact is TUI-only slash command
//   (slash_dispatch.rs). codex exec resume --last exists but treats
//   /compact as user message. No auto-compact in exec mode — context
//   managed by trimming skills/truncating, not summarizing. Tested 3x
//   exec resume --last with model_context_window=64, no PreCompact fired.
//
// Droid PreCompact H (1 skip): exec --session-id treats /compact as user
//   message. Slash dispatch is TUI-only. No auto-compact trigger: tested
//   compactionTokenLimit:100 (top-level + general nested + per-model +
//   --settings override), high Anthropic token counts (5000+500), usage
//   in message_start SSE — none triggered auto-compact. Custom model
//   lacks tokenizer metadata for context tracking.
//
// Droid PreCompact I (1 skip): /compact in TUI shows "Context Usage
//   Failed to load" dialog — can't compute context for custom model.
//   Auto-compact also doesn't trigger (same token tracking issue).
//   Canonical command is /compress (alias: /compact, /handoff). The
//   handler requires showCompactConfirmation callback with TUI dialog.
//
// Fixed (session 1):
//   Codex PreToolUse + PostToolUse (3 skips → 0): Hook matcher mismatch.
//     exec_command exposes as "Bash" via HookToolName::bash() in
//     codex-rs/core/src/tools/hook_names.rs. Added HookToolMatcher
//     field to decouple API tool name from hook matcher.
//   Gemini interactive (4 skips → 0): Two fixes. (1) selectedType:
//     "gemini-api-key" (was "gateway") with GEMINI_API_KEY env var.
//     GATEWAY routed through flash-lite planning model (no tools).
//     gemini-api-key gives full agent model access. (2) -m gemini-2.5-flash
//     skips flash-lite routing, uses streamGenerateContent with full
//     functionDeclarations (56KB+ tool payload).
//   Qwen interactive PreCompact (1 skip → 0): Positional prompt arg made
//     qwen run in headless mode. Removed prompt from InteractiveArgs,
//     now uses SendLine + SlowInput in actual TUI mode.
//
// Fixed (session 2):
//   Droid interactive PreToolUse + PostToolUse (2 skips → 0): TUI routes
//     LLM requests through Factory API proxy at /api/llm/a/v1/messages
//     (Anthropic Messages format), not /v1/chat/completions. Mock server
//     had no handler for this path — requests hit catch-all, got empty
//     200 responses. Added Factory proxy path handlers. Droid TUI sends
//     claude-haiku (tools=0, planning) then claude-opus (tools=18, agent).
//     hasTools check correctly skips planning request, fires tool call on
//     agent request.
//   Copilot interactive Prompt (1 skip → 0): Not a race condition after
//     all. The -i useEffect gates on VI (hooks ready). The real issue:
//     repo hooks at .copilot/hooks/ require folder trust ($a===1). Without
//     trust, hooks are skipped (VI set true without loading). Fix:
//     COPILOT_ALLOW_ALL=true bypasses folder trust, loads hooks eagerly.
//     User hooks (~/.config/copilot/hooks/) load eagerly regardless, but
//     repo hooks don't. Headless --prompt works because it awaits
//     loadDeferredRepoHooks synchronously before send().
//   Codex interactive PreCompact (1 skip → 0): Three combined fixes.
//     (1) SlowInput: crossterm can't handle burst SendLine post-startup,
//     needs char-by-char input (5ms delay). (2) OnboardingDismiss for
//     "Yes, continue" prompt. (3) Warmup prompt before /compact — context
//     was too short for compact without it. Regular SendLine sent /compact
//     but it was lost/garbled; with SlowInput the TUI processes it.
//
// TUI technology map:
//   Ink (React): claude, grok, droid, kimi, pi, qwen, gemini, opencode, kilo
//   Custom React renderer: copilot (S6 class, not Ink)
//   crossterm (Rust): codex (Bun-bundled codex-rs, startup input quarantine)
//   Ratatui (Rust): goose (crossterm works, no quarantine)
//   prompt_toolkit (Python): hermes
//
// PTY input compatibility:
//   SendLine works: claude, grok, goose, droid, kimi, pi, hermes, qwen
//   SendLine + SlowInput: gemini (anti-paste 30ms), qwen (/compress)
//   Prompt-in-args only: codex (startup quarantine), copilot (ICRNL race)
//   --prompt flag: opencode, kilo (TSPlugin via --prompt flag)
