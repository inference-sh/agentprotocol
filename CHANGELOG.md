# Changelog

What changed in each release of agentprotocol.

- **Library** is what callers of the Go packages see: `harness`, `driver`,
  `protocol`, `report` and the rest.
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

- A reinstall removes a source's old hook entries from every event, so an
  event the source no longer uses doesn't keep a stale entry. This now also
  holds for kiro's agent file and hermes's `config.yaml`, which is now merged
  as YAML and keeps the user's other settings.
- goose's config turns telemetry off. goose's opt-in question about telemetry
  was swallowing the start of the first typed prompt.

### Test suite

- New probes:
  - **parallel**: two tool calls in one turn, with interleaved deltas and
    reused call ids.
  - **cache-prefix**: the request carrying a tool's result must start with
    the request that asked for it, so prompt caching keeps working.
  - **tool-names**: tool names the agent sends must be valid for the model API.
  - **isolation**: no request may name a path in the real home directory.
  - **plugin**: the released `belt plugin install`, `status` and `uninstall`
    against the real agent, judged from the agent's own state.
  - **matchers**: belt's per-tool hook filters fire for the right tools on a
    live agent.
  - **skills**: install, replace and remove skills through the library, and
    check the agent sees each change.
- Checks that could pass while the behaviour was broken now require evidence.
  For example, a turn only counts once the prompt was actually sent.
- codex runs with a 32,000-token context window, so its installed skills are
  listed; the old window was too small for the skills list.

## v0.29.2 (2026-11-27)

### Library

- Detection reads an agent's version from its standard output first, so a
  warning printed on standard error is no longer reported as the version.

## v0.29.1 (2026-11-26)

### Library

- codex's plugin list is read from standard output only.
- pi's uninstall removes belt's extension from pi's settings.
- kilo and opencode name the test model in every mode. kilo 7.8.32 no longer
  runs a deprecated model.

## v0.29.0 (2026-11-22)

### Library

- **Breaking:** the old belt-specific install functions are gone: `Install`,
  `InstallWithCommand`, `Uninstall`, `HooksInstalled`, `HookConfig`,
  `HookConfigFor`, `HookTemplate`, `HookFileName`, `HooksTarget`,
  `GoosePluginDir`, `KiroBeltAgentName`, `KiroSelectBeltAgent` and
  `DetectResult.HooksPath`. Use `InstallSource`, `InstallPlugin` and
  `PluginState` with your own plugin source. Nothing in `harness` names belt
  any more.
- Plugin sources: a source lists the events it wants and, for each event, the
  tools it fires for, its timeout and whether it may run without waiting.
  `RenderHooks` writes the closest config each agent supports and returns a
  note for everything it had to leave out.
- `InstallSource` and `UninstallSource` write or remove one source's hooks
  and keep every other hook in the file.
- `InstallPlugin` and `UninstallPlugin` install a source through the agent's
  own plugin manager where it has one (claude, codex). Elsewhere they copy its
  skills, write its hook file and run the agent's registration step.
  `PluginState` reports what is installed and enabled.
- A strict hook is left out on agents that can't match its tools, instead of
  firing on every tool.
- Install writes hooks only. It no longer writes the test suite's permission
  and mock-model settings into a user's config.
- claude's most specific settings file decides whether a plugin is enabled.
- omp waits for its MCP servers before its first turn, so caller tools are
  there from the start.
- omp 19.1.0 in direct mode turns off its built-in `report_issue` tool.

### Test suite

- `skills.listed` runs for every agent.
- A TUI session is ended through its session-end hook, the way a user would
  end it.
