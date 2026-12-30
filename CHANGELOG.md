# Changelog

What changed in each release of agentprotocol.

- **Breaking changes** and **Library** are what callers of the Go packages
  see: `harness`, `driver`, `protocol`, `report` and the rest.
- **Agents** are adjustments for a specific agent version.
- **Test suite** is the conformance suite in `conformance/`, which runs every
  agent nightly. Its changes don't affect library callers.

How each agent itself changed from version to version is recorded separately,
in `harness/history/<agent>.json`, which the nightly keeps up to date.

Every pull request that changes library code adds a line under
**Unreleased**. When a version is tagged, that section becomes the version's
section, and the release workflow copies it into the GitHub release.

Releases before v0.29.0 have no entries here; see the
[tags](https://github.com/inference-sh/agentprotocol/tags) and their commits.

## Unreleased

### Library

- `harness.InstallAgent` installs an agent for the user running it, with no
  root and no sudo: Claude Code from its native installer and Codex from its
  GitHub release (neither needs node; the Codex tarball is checked against a
  pinned sha256), npm agents with `--prefix ~/.local`, pip agents with
  `--user`, and the vendors' own installers for cursor, grok, kiro and goose.
  It installs the newest tested version unless asked for another, accepts
  only a strict version string, serialises concurrent installs of one agent,
  and returns the binary, the directory to put on PATH, the support verdict,
  or a fixed reason code (`missing_prerequisite` with the missing commands,
  `checksum_mismatch`, `version_mismatch`, ...). `harness.AgentInstallable`
  checks platform and prerequisites without installing.
- `harness.PinnedInstallCmd` moved here from `conformance/runner`, which
  keeps a wrapper.
- Detection's known-path probe also looks in each agent's `InstallBinDirs`,
  so an agent installed under `$HOME` is found from a service's bare PATH.
- `harness.StartLogin` runs an agent's own sign-in on a machine with no
  browser and relays it: `Prompt` returns the link (checked against the
  flow's `AllowedHosts`, https only) and a device code to show or whether a
  code must be pasted back, `Submit` passes a pasted code on stdin (once,
  trimmed, no control characters), `Wait` reports `succeeded` only once the
  agent's status check confirms a saved login with its credential variables
  removed, and `Cancel` ends the whole process group. A sign-in outlives the
  context that started it and ends at the link's expiry or after
  `LoginDefaultLimit`. Results are fixed reason codes (`code_rejected`,
  `link_not_allowed`, `not_signed_in_after`, ...); no agent output reaches
  them. Flows are recorded on `AuthMethod.Flow` for Claude Code (`claude auth
  login`, paste a code) and Codex (`codex login --device-auth`, a device
  code); both are unproven (`ProvenOn` empty) until a real sign-in completes.
  `LoginOffers`, `LoginHosts` and `CheckLoginURL` let a server make the same
  checks.
- A turn that fails for want of a login is an error event with code
  `login_required` (`model.ErrorCodeLoginRequired`) and `env_var` naming the
  variable the agent signed in with, if any; `driver.LoginRequired` turns it
  into a `*harness.LoginRequiredError` (errors.Is
  `harness.ErrLoginRequired`). Claude Code: an assistant message with
  `error: authentication_failed`; Codex: a 401 or `codexErrorInfo:
  unauthorized`. `harness.CredentialEnvInUse` names the variable. Claude's
  `KeyEnv` now lists `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_API_KEY` and
  `ANTHROPIC_AUTH_TOKEN` (measured: each is used over a saved login).
- The Codex driver no longer marks a turn active again when its
  `turn/completed` arrived before the `turn/start` reply was handled, which
  sent the next prompt as a steer into the finished turn.
- `AgentInstallOptions.SHA256`: a caller's checksum for a codex version the
  table pins none for (a pinned sum always wins). The public options still
  take no "latest".

### Test suite

- Nightly `userinstall` jobs install Claude Code and Codex with
  `InstallAgent` as an ordinary user on plain Ubuntu 22.04 and 24.04 images;
  triage reports a failure as `userinstall-fail`.
- The nightly `userinstall` jobs cover every agent with an install command,
  on its tested version and the vendor's newest release (`conformance/latest`),
  as a plain user with no sudo; npm and pip agents also run on an image with
  node and pip, and gemini once without, where `missing_prerequisite` is the
  result. Claude Code and Codex also start their sign-in up to the link and
  code (`userlogin --probe`): `ok`, `changed` (no link, another host, a code
  missing, a wrong code no longer `code_rejected`) or `couldnt_check`. Only
  the tested version fails a job; the newest is a warning.
- `conformance/cmd/agentreport` writes the agents report,
  `conformance/docs/agents.md` and `agents.json`: per agent, how it installs
  and every sign-in method (how it works, plan, command or variable, works
  without a terminal, how far it is proven, last checked, flagged after 7
  nights without a real check). The nightly's report job puts it and what
  needs attention in the run summary; History commits it. It replaces the
  hand-written sign-in table in the README.
- cursor 2026.12.29-c9d2c23 packs its ExecServerMessage schema (field
  numbers left out when sequential, oneof markers as a character on the
  name), so the probe that reads the exec types out of the bundle found 7 of
  34. It reads both layouts again.

## v0.29.6 (2026-12-29)

### Library

- `harness.Direct.ToolNameVersions` and `ToolNameAt(version)`: a direct row's
  tool-name template can differ by installed version. droid 1.32.2 names MCP
  tools `server__tool` (was `server___tool`); its row now uses the new name and
  keeps the old one for earlier versions. `llm.Harness.Version` picks between
  them (empty is the newest).
- `harness.FeatureSkillDescriptions`: whether an agent sends installed skills'
  descriptions to the model. codex from 0.176.0 and qwen from 0.30.0 send
  names only, so `Compatibility` reports the feature missing there.
- ACP driver: a permission request still waiting on a person is answered
  `cancelled` when the session is interrupted or its turn ends, and the caller
  gets its `approval.resolved`. Before, it stayed parked until the session
  closed, and an agent that waits for that answer could hang on interrupt. Two
  requests sharing a tool-call id now stay separate (`call_x`, `call_x#1`).

### Agents

- kimi 2.9.0: the first-run trust dialog is now "Trust this project?"; the
  interactive driver matches both it and the older "Trust this folder?".
- cursor 2026.12.14: `cursor-agent acp` refuses an untrusted folder
  ("Workspace Trust Required"). Only the suite starts it with `--trust`, for
  its own test repo; the driver leaves that choice to the user.
- qwen 0.30.1: a new built-in tool, `prune_tool_result`, is now in the direct
  row's `tools.disabled`, so direct sessions still offer only the caller's tools.
- qwen 0.33.1: a new built-in tool, `get_context_remaining`, is now in the direct
  row's `tools.disabled` as well.

## v0.29.5 (2026-12-01)

### Library

- ACP `initialize` waits up to 5 minutes (`acp.DefaultInitTimeout`,
  `Client.InitTimeout`) instead of the 60-second call limit. opencode installs
  a TypeScript plugin's dependencies before it answers, which took over three
  minutes on CI runners on 2026-12-01.

## v0.29.4 (2026-11-30)

### Library

- kilo is detected when `~/.kilocode` (its skills and rules) or
  `~/.config/kilo` (its config) exists, not only `~/.kilo`. Users who never
  installed a kilo plugin and have no `kilo` on `PATH` were missed.

### Test suite

- The expected surfaces accept omp 19.3.0's new `--prepaint` and `--preset`
  options and pi 1.7.0's `--agent-dir`.

## v0.29.3 (2026-11-27)

### Library

- Reinstalling a plugin removes its entries from every hook event in kiro's
  and hermes's files, so an event the plugin no longer asks for (kiro's
  `preToolUse`) stops running (#42).
- hermes's `~/.hermes/config.yaml` is merged as YAML: no second top-level
  `hooks:` key (invalid YAML), and no old block left after uninstall (#42).
- goose's config turns telemetry off. goose's opt-in question about telemetry
  was swallowing the start of the first typed prompt (#39).

### Test suite

- New probes:
  - **parallel**: two tool calls in one turn, with interleaved deltas and
    reused call ids (#37).
  - **cache-prefix**: the request carrying a tool's result must start with
    the request that asked for it, so prompt caching keeps working (#37).
  - **tool-names**: tool names the agent sends must be valid for the model
    API (#37).
  - **isolation**: no request may name a path in the real home directory
    (#37).
  - **plugin**: the released `belt plugin install`, `status` and `uninstall`
    against the real agent, judged from the agent's own state (#40).
  - **matchers**: belt's per-tool hook filters fire for the right tools on a
    live agent (#41).
  - **skills**: install, replace and remove skills through the library, and
    check the agent sees each change (#43).
- Checks that could pass while the behaviour was broken now require evidence.
  For example, a turn only counts once the prompt was actually sent (#39).
- codex runs with a 32,000-token context window, so it lists installed
  skills again (#41).

## v0.29.2 (2026-11-27)

### Library

- Version detection reads the version from standard output before standard
  error, so a warning codex prints on standard error (its `/tmp` notice) is
  no longer reported as its version (#38).

## v0.29.1 (2026-11-26)

### Library

- codex: plugin status reads codex's plugin list from standard output only,
  so warnings on standard error no longer break it.
- pi: uninstall also removes the extension from pi's settings.

### Agents

- kilo and opencode state the test model in every mode; kilo 7.8.32 no
  longer runs a deprecated one.
- opencode states the test model's image input instead of taking it from
  models.dev, and sends seeded images.
- kimi 2.8.0's direct mode is pure again.

### Test suite

- Nightly drift accepted for copilot and kiro.

## v0.29.0 (2026-11-22)

### Breaking changes

- The legacy belt install functions in `harness` are removed: `Install`,
  `InstallWithCommand`, `Uninstall`, `HooksInstalled`, `HookConfig`,
  `HookConfigFor`, `HookTemplate`, `HookFileName`, `HooksTarget` and
  `GoosePluginDir`. Use `InstallSource`, `InstallPlugin` and `PluginState`
  with your own plugin source. `KnownAgentNames` stays.
- `DetectResult.HooksPath` and the kiro helpers (`KiroBeltAgentName`,
  `KiroSelectBeltAgent`) are removed. Use `Harness.HookPath(source)`.
- goose's `HookConfigDir` template changed.
- Install writes only hooks. The test suite's permissions and mock-model
  settings now live in `Harness.TestSettings` and are no longer written into
  users' agent configs.

### Library

- `PluginSource` and `HookSpec` describe a plugin's hooks for each event:
  which tools a hook fires for, its timeout, whether it may run async, and
  `Strict`, which leaves out a hook whose tools can't be matched.
- `RenderHooks` builds each agent's hook config from a plugin source and
  returns a note for anything the agent can't carry.
- `InstallSource`, `UninstallSource` and `SourceHooksInstalled` write and
  remove one plugin source's hooks and keep every other hook in the file.
- `InstallPlugin`, `UninstallPlugin` and `PluginState` manage a plugin,
  through the agent's own plugin manager where it has one (claude, codex).
  For claude, the most specific settings file decides whether it is enabled.
- `InstallSkill`, `RemoveSkill`, `ListSkills` and `SkillsPath` manage skills.
- New `SessionEnd` event, supported on claude and droid.
- New registry fields: `ToolNames`, `HookAsync`, `TestSettings`.

### Agents

- omp 19.1.0's direct mode turns off Auto-QA's `report_issue` tool, and omp
  waits for the session's MCP servers before its first turn.
- qwen 0.28.3 adds a date reminder in direct mode.
- kimi 2.7.2 drops its server.

### Test suite

- New checks: `hook.pre-tool.stdin` and `hook.post-tool.stdin` (a hook must
  read standard input within 500ms), `skills.listed`, and session-end.
- A TUI session is ended through its session-end hook, the way a user would
  end it.
- Known issue: codex doesn't list skills from `~/.agents/skills` (fixed in
  v0.29.3).
