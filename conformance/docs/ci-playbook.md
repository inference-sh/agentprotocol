# CI playbook: a red nightly

Commands run from `conformance/` in the agentprotocol repository.

The nightly fails on any change, so most red nights are drift: an agent
released something new. This is the path from a red run to a green one, in
the order to follow it. Every step works from the failed run's artifacts; no
agent is re-run until the last step.

## 1. Triage

```bash
tests/triage.sh                # latest completed Nightly
tests/triage.sh <run-id>       # a specific run
```

The script downloads the artifacts of each failed job and classes every
failure (`triage.md` for people, `triage.json` for automation). It exits 0
when every failure is `auto`, 1 when any needs review.

| class | means | action |
|---|---|---|
| `surface-added` (auto) | `--help` lists new commands or flags, none gone | accept (step 2) |
| `hidden-new` (auto) | a new `surface/hidden.<name>` that works (`pass:*`) | accept (step 2) |
| `already-accepted` (auto) | `tests/expected` already matches the run: fixed since | nothing |
| `surface-removed` | a command or flag left `--help` | check the registry and belt's hooks for it: `grep -rn -- '<flag>' ~/inference/go/agentprotocol`. Used → a break, fix the driver. Unused → accept by hand |
| `protocol-unused` | a hidden entry point answers ACP/JSON-RPC and the registry does not drive it | the finding that caught cursor's `acp`. Decide whether the registry should use it; record the decision in the README's hidden-command list, then accept |
| `check-new` | a new check id outside `surface/hidden.*` | expected only after a probe change here. Nightly on unchanged code → the agent took a new path; read the message in `probes.log` |
| `check-gone` | a check is no longer reported | the probe stopped reaching that point. Read `<run>.log` in the artifact; usually an earlier step failed |
| `outcome-changed` | a check answered differently | the case the gate exists for. `pass → fail/skip` is a regression in the agent or the runner: reproduce with `--agent-version` (old vs new), then fix the driver or record it as a finding. `fail/finding → pass` is an agent fix: accept and note it |
| `run-incomplete` | a probe run left no report | a timeout or crash. Rerun the job once (step 4); twice in a row is a hang to debug |
| `modes-fail` | a modes job failed | read the log. `VERSION —` / `installed but will not run` is a broken release (wait a day, it auto-updates). `hook did not fire` / `no requests` with a good version is usually an install flake: rerun once |
| `userinstall-fail` | `harness.InstallAgent` failed for an ordinary user (no root, no sudo, no node) on a plain Ubuntu image | read the log's `install:` line: its `reason` is the code. `checksum_mismatch` or `no_checksum` for codex means `codexSHA256` in harness/agentinstall.go lacks the new version's sums (copy them from the GitHub release assets' digests); `install_failed` with a download error is usually a flake (rerun once); `version_mismatch` means the vendor installer ignored the pinned version |
| `infra` | a job failed without the artifact its class needs | runner, network or build step. Rerun |

One review item on an agent holds back that agent's whole probe file:
`--update-expected` would accept the review item with the drift.

## 2. Accept drift

```bash
tests/triage.sh <run-id> --apply
```

writes the new surface snapshots and probe files for the auto classes, then
prints what it changed. Check it compares clean against the same artifacts:

```bash
go run . --harness <agent> --compare tests/expected/<agent>.json --reports $OUT/art/probes-<agent>
```

Scan the new commands before committing. A surface change is also news: a new
`mcp` subcommand, an ACP flag, a `--desktop` mode may be something belt
should use. Put anything notable in the commit body.

Update the README's compatibility matrix in the same commit when a version
left its row (`major.minor.x`; cursor is a build date). The versions are in
the artifacts:

```bash
for f in $OUT/art/surface-*/*.version; do echo "$(basename $f .version): $(cat $f)"; done
```

Commit message: `nightly <run-id>: <agent> <version> <what's new>, ...`.

## 3. Review items

Work each by its row above. When the fix is in the runner or agentprotocol,
regenerate that agent's probe file in Docker and compare clean on a second run
(README, CI → Expected outcomes). When the change is accepted as the agent's
new behaviour, `--apply` will not write it; regenerate the file the same way.

A check that differs between identical runs goes under `nondeterministic`
with the outcomes seen and the reason, and only after a runner fix was ruled
out.

## 4. Confirm

```bash
git push
gh workflow run nightly.yml -f agents=<agent>,<agent>
gh run watch -R inference-sh/agentprotocol $(gh run list -R inference-sh/agentprotocol -w Nightly -L 1 --json databaseId -q '.[0].databaseId')
```

Done when that run is green. The next scheduled run is the second confirmation.

## Automation

`.github/workflows/triage.yml` runs `tests/triage.sh <run> --apply` after
every failed Nightly on dev, the default branch where the schedule runs (or `gh workflow run triage.yml -f run=<id>`).
dev takes changes only through a pull request (the organization's ruleset),
so the accepted drift always goes to the branch `triage/<run>` as
`nightly <run>: accept drift (<agents>)`:

- every failure auto: dispatches a nightly for those agents on the branch.
  When it is green, the autopilot bundles it into its pull request into
  dev (or open one from the branch yourself). The
  README matrix is left to a person; the versions are in the triage job's
  summary.
- any failure needs review: writes the table to the job summary and fails,
  naming the review classes. Work them from this playbook on the branch, then
  merge it or drop it.

A new failure mode gets a class here first, then a row in the table, then a
branch in the script.

## Autopilot

An inference.sh agent, `agentprotocol-autopilot`, takes the "every failure
auto" case off a person's hands. It runs hourly as `inference-builder[bot]`
and keeps one rolling branch, `autopilot-updates`, with one pull request to
dev:

- The branch is `history/auto` (or dev when history has not moved) plus the
  commit of every `triage/<run>` branch whose Triage run passed and whose
  confirming nightly passed. It is rebuilt from current dev each time it
  changes, so it is always a fast-forward.
- `.github/workflows/autopilot.yml` runs the full nightly on that pull
  request, since the bot cannot dispatch workflows. With the pull request
  checks and the inference-reviewer approval, that is the gate.
- When everything on the head commit is green, the agent merges with rebase
  if its MERGE switch is on, and otherwise asks for a merge on the pull
  request. Afterwards it deletes the triage branches it included.
- A night that needs review (Triage failed), or an autopilot nightly that
  fails, opens or updates one issue, "autopilot: needs review", assigned to
  the maintainer. Review items still follow sections 3 and 4.

It never edits code, never accepts a review item, never tags or releases, and
never pushes dev or main itself. main changes only when the deployer
promotes a dev commit whose full nightly passed.
