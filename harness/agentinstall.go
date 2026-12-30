package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// InstallAgent puts an agent in place for the user running it, with no root and
// no sudo: every binary lands under $HOME (npm into ~/.local, pip --user,
// the vendors' own per-user installers). It is the product path; the
// conformance nightly keeps installing with InstallCmd in its container.

// InstallReason says why InstallAgent or AgentInstallable could not install an agent.
// It is a fixed code: callers word it for people, and no installer output
// ever reaches it.
type InstallReason string

const (
	InstallUnknownAgent        InstallReason = "unknown_agent"
	InstallUnsupportedPlatform InstallReason = "unsupported_platform"
	InstallMissingPrereq       InstallReason = "missing_prerequisite"
	InstallNoTestedVersion     InstallReason = "no_tested_version"
	InstallInvalidVersion      InstallReason = "invalid_version"
	// InstallNotPinnable: the agent's installer cannot select this version
	// (cursor installs by build id, and a tested version recorded as its
	// date alone names none).
	InstallNotPinnable      InstallReason = "not_pinnable"
	InstallNoChecksum       InstallReason = "no_checksum"
	InstallChecksumMismatch InstallReason = "checksum_mismatch"
	InstallFailed           InstallReason = "install_failed"
	InstallNotFoundAfter    InstallReason = "not_found_after_install"
	InstallVersionMismatch  InstallReason = "version_mismatch"
	InstallCancelled        InstallReason = "cancelled"
)

// AgentInstallOptions are InstallAgent's inputs.
type AgentInstallOptions struct {
	// Version is the version to install as the agent prints it ("2.1.323").
	// Empty installs the newest version inference has tested (Tested.Max,
	// or for an agent installed from checksummed downloads the newest
	// tested version with a checksum).
	Version string
	// Env is added to os.Environ for the installer. A HOME entry selects
	// the user directory to install into.
	Env []string
	// Log receives the installer's output; nil drops it. It can name
	// download URLs and paths, never a credential.
	Log io.Writer
	// SHA256 is the sha256 to check a checksummed download (codex) against
	// when the table pins none for Version on this platform, as 64 hex
	// digits. A pinned sum always wins; without either the install is
	// refused with no_checksum. For a caller that has the vendor's own
	// digest for a version newer than the table (the nightly).
	SHA256 string
}

// AgentInstallResult is what Install did, shaped for display.
type AgentInstallResult struct {
	Agent   string `json:"agent"`
	Version string `json:"version,omitempty"`
	// Binary is the installed binary's absolute path.
	Binary string `json:"binary,omitempty"`
	// BinDir is the directory to put on the PATH of whatever runs the
	// agent; a service's PATH usually lacks it.
	BinDir  string          `json:"bin_dir,omitempty"`
	Support *SupportVerdict `json:"support,omitempty"`
	// Reason is set when the install failed or cannot run here.
	Reason InstallReason `json:"reason,omitempty"`
	// Missing names the commands a missing_prerequisite needs ("node").
	Missing []string `json:"missing,omitempty"`
}

// AgentInstallError is InstallAgent's error: Reason as an error.
type AgentInstallError struct {
	Agent  string
	Reason InstallReason
}

func (e *AgentInstallError) Error() string {
	return fmt.Sprintf("harness: install %s: %s", e.Agent, e.Reason)
}

// InstallTimeout bounds an install when the caller's context has no
// deadline.
var InstallTimeout = 10 * time.Minute

// InstallVersionTimeout bounds the --version run that checks an install.
var InstallVersionTimeout = 20 * time.Second

// strictVersionRe is a release version as Install accepts it: dotted
// numbers and an optional prerelease of letters, digits and dots, or a
// cursor build id. Versions reach installer scripts, so nothing else is
// let through.
var strictVersionRe = regexp.MustCompile(`^(?:[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.]+)?|[0-9]{4}\.[0-9]{2}\.[0-9]{2}-[0-9a-f]{7})$`)

// installPlan is how one agent version is installed on one platform.
type installPlan struct {
	argv []string
	// needs are commands that must be on PATH first; "a|b" is either.
	needs []string
	// binDir is where the binary lands, relative to $HOME.
	binDir string
	// checksumExit is the exit code the plan's script uses for a download
	// that did not match its checksum; 0 when it checks none.
	checksumExit int
	// npmPkg is pkg@version for an npm install, whose engines field
	// (node, bun) is checked before installing.
	npmPkg string
}

// userInstaller plans an install for agents whose registry InstallCmd does
// not suit a per-user install (npm -g into a root prefix) or that ship a
// standalone build needing no runtime.
type userInstaller struct {
	// plan's sum is a caller's checksum for a version the table pins none
	// for (AgentInstallOptions.SHA256), "" when there is none.
	plan func(h Harness, version, goos, goarch, sum string) (installPlan, InstallReason)
	// sums pins sha256 per version and target for checksummed downloads.
	sums map[string]map[string]string
}

var userInstallers = map[string]userInstaller{
	// Claude Code's native installer: a standalone binary (no node),
	// ~/.local/bin/claude linking into ~/.local/share/claude/versions. It
	// takes the version as its first argument and checks the download's
	// sha256 against Anthropic's manifest itself.
	"claude": {plan: func(h Harness, v, goos, goarch, _ string) (installPlan, InstallReason) {
		if (goos != "linux" && goos != "darwin") || (goarch != "amd64" && goarch != "arm64") {
			return installPlan{}, InstallUnsupportedPlatform
		}
		return installPlan{
			argv: []string{"sh", "-c", `set -e; t=$(mktemp); trap 'rm -f "$t"' EXIT; ` +
				`curl -fsSL --retry 3 -o "$t" https://claude.ai/install.sh; bash "$t" "$1"`, "sh", v},
			needs:  []string{"curl", "bash"},
			binDir: ".local/bin",
		}, ""
	}},
	// Codex's GitHub release: one static binary per target. The tarball is
	// checked against sums, unpacked beside the target and renamed into
	// place, so a concurrent run never sees half a binary.
	"codex": {
		plan: func(h Harness, v, goos, goarch, given string) (installPlan, InstallReason) {
			t := codexTarget(goos, goarch)
			if t == "" {
				return installPlan{}, InstallUnsupportedPlatform
			}
			sum := codexSHA256[v][t]
			if sum == "" && sha256Re.MatchString(given) {
				sum = strings.ToLower(given)
			}
			if sum == "" {
				return installPlan{}, InstallNoChecksum
			}
			return installPlan{
				argv: []string{"sh", "-c", `set -e; v=$1; t=$2; sum=$3; bin=$HOME/.local/bin; mkdir -p "$bin"; ` +
					`d=$(mktemp -d "$bin/.codex-install.XXXXXX"); trap 'rm -rf "$d"' EXIT; ` +
					`curl -fsSL --retry 3 -o "$d/c.tgz" "https://github.com/openai/codex/releases/download/rust-v$v/codex-$t.tar.gz"; ` +
					`if command -v sha256sum >/dev/null; then got=$(sha256sum "$d/c.tgz"); else got=$(shasum -a 256 "$d/c.tgz"); fi; ` +
					`[ "${got%% *}" = "$sum" ] || exit 3; ` +
					`tar -xzf "$d/c.tgz" -C "$d"; chmod 755 "$d/codex-$t"; mv -f "$d/codex-$t" "$bin/codex"`,
					"sh", v, t, sum},
				needs:        []string{"curl", "tar", "sha256sum|shasum"},
				binDir:       ".local/bin",
				checksumExit: 3,
			}, ""
		},
		sums: codexSHA256,
	},
}

func codexTarget(goos, goarch string) string {
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[goarch]
	if arch == "" {
		return ""
	}
	switch goos {
	case "linux":
		return arch + "-unknown-linux-musl"
	case "darwin":
		return arch + "-apple-darwin"
	}
	return ""
}

// scriptNeeds are what the registry's installer scripts run besides sh,
// and the platforms their downloads exist for.
var scriptInstallers = map[string]struct {
	needs     []string
	platforms []string // goos/goarch
}{
	"cursor": {[]string{"curl", "bash"}, []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"}},
	"grok":   {[]string{"curl", "bash"}, []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"}},
	"kiro":   {[]string{"curl", "unzip"}, []string{"linux/amd64", "linux/arm64"}},
	"goose":  {[]string{"curl", "tar", "bzip2"}, []string{"linux/amd64"}},
}

// defaultInstallVersion is the version Install installs when none is
// asked for.
func defaultInstallVersion(h Harness) string {
	ui, ok := userInstallers[h.Name]
	if !ok || ui.sums == nil {
		return h.Tested.Max
	}
	if _, ok := ui.sums[h.Tested.Max]; ok {
		return h.Tested.Max
	}
	best := ""
	for v := range ui.sums {
		if h.Tested.Min != "" && !versionAtLeast(v, h.Tested.Min) {
			continue
		}
		if h.Tested.Max != "" && !versionAtLeast(h.Tested.Max, v) {
			continue
		}
		if best == "" || versionAtLeast(v, best) {
			best = v
		}
	}
	return best
}

// planInstall plans installing version of h on goos/goarch for the user
// whose home is home.
func planInstall(h Harness, version, home, goos, goarch string) (installPlan, InstallReason) {
	return planInstallSum(h, version, home, goos, goarch, "")
}

var sha256Re = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// planInstallSum is planInstall with a caller's checksum for a version the
// table pins none for.
func planInstallSum(h Harness, version, home, goos, goarch, sum string) (installPlan, InstallReason) {
	if !strictVersionRe.MatchString(version) {
		return installPlan{}, InstallInvalidVersion
	}
	if ui, ok := userInstallers[h.Name]; ok {
		return ui.plan(h, version, goos, goarch, sum)
	}
	if len(h.InstallCmd) == 0 || (goos != "linux" && goos != "darwin") {
		return installPlan{}, InstallUnsupportedPlatform
	}
	pinned, err := PinnedInstallCmd(h, version)
	if err != nil {
		return installPlan{}, InstallNotPinnable
	}
	binDir := ".local/bin"
	if len(h.InstallBinDirs) > 0 {
		binDir = h.InstallBinDirs[0]
	}
	switch filepath.Base(h.InstallCmd[0]) {
	case "npm":
		// npm install -g --prefix ~/.local: the global install into a
		// directory the user owns, binaries in ~/.local/bin.
		argv := []string{pinned[0], pinned[1], "-g", "--prefix", filepath.Join(home, ".local")}
		for _, a := range pinned[2:] {
			if a != "-g" && a != "--global" {
				argv = append(argv, a)
			}
		}
		return installPlan{argv: argv, needs: []string{"node", "npm"}, binDir: ".local/bin", npmPkg: argv[len(argv)-1]}, ""
	case "pip", "pip3":
		argv := []string{"python3", "-m", "pip", "install", "--user"}
		argv = append(argv, pinned[2:]...)
		return installPlan{argv: argv, needs: []string{"python3", "python3 -m pip"}, binDir: ".local/bin"}, ""
	}
	si, ok := scriptInstallers[h.Name]
	if !ok || !contains(si.platforms, goos+"/"+goarch) {
		return installPlan{}, InstallUnsupportedPlatform
	}
	return installPlan{argv: pinned, needs: si.needs, binDir: binDir}, ""
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// missingPrereqs returns the needs not met with PATH set to path.
func missingPrereqs(ctx context.Context, needs []string, env []string) []string {
	var missing []string
	for _, n := range needs {
		if strings.HasPrefix(n, "python3 -m pip") {
			cmd := exec.CommandContext(ctx, "python3", "-m", "pip", "--version")
			cmd.Env = env
			cmd.WaitDelay = 500 * time.Millisecond
			if cmd.Run() != nil {
				missing = append(missing, "pip")
			}
			continue
		}
		found := false
		for _, alt := range strings.Split(n, "|") {
			if lookPathIn(alt, env) != "" {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, n)
		}
	}
	return missing
}

// lookPathIn is exec.LookPath against the PATH in env.
func lookPathIn(file string, env []string) string {
	for _, dir := range filepath.SplitList(lookupEnv(env, "PATH")) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, file)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// installEnv is os.Environ with extra appended, HOME resolved, and the
// per-user bin directories first on PATH.
func installEnv(extra []string) (env []string, home string) {
	env = append(os.Environ(), extra...)
	home = lookupEnv(env, "HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
		env = append(env, "HOME="+home)
	}
	path := lookupEnv(env, "PATH")
	for _, d := range []string{".local/bin"} {
		p := filepath.Join(home, d)
		if !contains(filepath.SplitList(path), p) {
			path = p + string(os.PathListSeparator) + path
		}
	}
	return append(env, "PATH="+path), home
}

// AgentInstallable reports whether Install could install the agent's default
// version here, checking platform and prerequisites. It downloads
// nothing; the only thing it runs is `python3 -m pip --version` for pip
// agents.
func AgentInstallable(ctx context.Context, name string, env ...string) AgentInstallResult {
	h, ok := All[name]
	if !ok {
		return AgentInstallResult{Agent: name, Reason: InstallUnknownAgent}
	}
	r := AgentInstallResult{Agent: name, Version: defaultInstallVersion(h)}
	if r.Version == "" {
		r.Reason = InstallNoTestedVersion
		return r
	}
	env, home := installEnv(env)
	plan, reason := planInstall(h, r.Version, home, runtime.GOOS, runtime.GOARCH)
	if reason != "" {
		r.Reason = reason
		return r
	}
	if r.Missing = missingPrereqs(ctx, plan.needs, env); len(r.Missing) == 0 && plan.npmPkg != "" {
		r.Missing = enginesMissing(ctx, plan.npmPkg, env)
	}
	if len(r.Missing) > 0 {
		r.Reason = InstallMissingPrereq
	}
	return r
}

// InstallAgent installs the agent named name for the current user (or the HOME
// in o.Env) and reports where it landed. A non-nil error is an
// *AgentInstallError carrying the same Reason as the result. Two Installs of one
// agent for one user run one after the other.
func InstallAgent(ctx context.Context, name string, o AgentInstallOptions) (AgentInstallResult, error) {
	r, err := install(ctx, name, o, runtime.GOOS, runtime.GOARCH)
	if r.Reason != "" {
		return r, &AgentInstallError{Agent: name, Reason: r.Reason}
	}
	return r, err
}

func install(ctx context.Context, name string, o AgentInstallOptions, goos, goarch string) (AgentInstallResult, error) {
	h, ok := All[name]
	if !ok {
		return AgentInstallResult{Agent: name, Reason: InstallUnknownAgent}, nil
	}
	r := AgentInstallResult{Agent: name, Version: o.Version}
	if r.Version == "" {
		if r.Version = defaultInstallVersion(h); r.Version == "" {
			r.Reason = InstallNoTestedVersion
			return r, nil
		}
	}
	env, home := installEnv(o.Env)
	plan, reason := planInstallSum(h, r.Version, home, goos, goarch, o.SHA256)
	if reason != "" {
		r.Reason = reason
		return r, nil
	}
	if _, has := ctx.Deadline(); !has {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, InstallTimeout)
		defer cancel()
	}
	if r.Missing = missingPrereqs(ctx, plan.needs, env); len(r.Missing) == 0 && plan.npmPkg != "" {
		r.Missing = enginesMissing(ctx, plan.npmPkg, env)
	}
	if len(r.Missing) > 0 {
		r.Reason = InstallMissingPrereq
		return r, nil
	}
	r.BinDir = filepath.Join(home, plan.binDir)
	if !contains(filepath.SplitList(lookupEnv(env, "PATH")), r.BinDir) {
		env = append(env, "PATH="+r.BinDir+string(os.PathListSeparator)+lookupEnv(env, "PATH"))
	}

	unlock, err := lockFile(ctx, filepath.Join(home, ".local", "state", "agentprotocol", "install-"+name+".lock"))
	if err != nil {
		if ctx.Err() != nil {
			r.Reason = InstallCancelled
			return r, nil
		}
		r.Reason = InstallFailed
		return r, err
	}
	defer unlock()

	log := o.Log
	if log == nil {
		log = io.Discard
	}
	cmd := exec.CommandContext(ctx, plan.argv[0], plan.argv[1:]...)
	cmd.Env, cmd.Dir = env, home
	cmd.Stdout, cmd.Stderr = log, log
	cmd.WaitDelay = 2 * time.Second
	ownProcessGroup(cmd)
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		switch {
		case ctx.Err() != nil:
			r.Reason = InstallCancelled
		case plan.checksumExit != 0 && errors.As(err, &ee) && ee.ExitCode() == plan.checksumExit:
			r.Reason = InstallChecksumMismatch
		default:
			r.Reason = InstallFailed
		}
		return r, err
	}

	r.Binary = filepath.Join(r.BinDir, h.Binary)
	if _, err := os.Stat(r.Binary); err != nil {
		if r.Binary = lookPathIn(h.Binary, env); r.Binary == "" {
			r.Reason = InstallNotFoundAfter
			return r, nil
		}
		r.BinDir = filepath.Dir(r.Binary)
	}
	// A first start right after an install can be slow (gemini takes ~2s
	// on node 24, more on a busy machine); this runs once, so it can wait.
	printed := getVersionWithin(r.Binary, InstallVersionTimeout)
	if !installedIs(printed, r.Version) {
		r.Reason = InstallVersionMismatch
		r.Version = ParseVersion(printed)
		return r, nil
	}
	sv := h.Support(printed)
	r.Support = &sv
	return r, nil
}

// installedIs reports whether an agent that printed printed for --version
// is version want.
func installedIs(printed, want string) bool {
	if strings.Contains(want, "-") {
		// A cursor build id or a prerelease: the whole string must appear,
		// bounded so 1.0.0-rc.1 does not match 1.0.0-rc.10.
		re := regexp.MustCompile(`(^|[^0-9A-Za-z.])` + regexp.QuoteMeta(want) + `($|[^0-9A-Za-z.])`)
		return re.MatchString(printed)
	}
	c, ok := CompareVersions(printed, want)
	return ok && c == 0
}

// codexSHA256 is the sha256 of codex-<target>.tar.gz per release, from the
// GitHub release assets' digests. Add the new version's sums when
// Tested.Max moves; until then InstallAgent offers the newest tested
// version listed here.
var codexSHA256 = map[string]map[string]string{
	"0.180.0": {
		"x86_64-unknown-linux-musl":  "5e71d014a798f154f0bf569f7b3b580b6506ddc3981fadbe8c7947c9bb8ea008",
		"aarch64-unknown-linux-musl": "4ed8e88d543f90fb5d695303f739f3ec50a515cf1d8cf04f6c24e3d5c9b7409c",
		"x86_64-apple-darwin":        "5254d568880ea6a8d255db68bd43d8e31e92a99e8b48514e23c5f3229a8beb9b",
		"aarch64-apple-darwin":       "831d567bcae971710c6f8ea876dc25c386d25b1f4c9149fad421e506ab5ade8a",
	},
	"0.169.0": {
		"x86_64-unknown-linux-musl":  "9af4d751fce183faedea629437d5252dbf458eeb04130cf4f97be844621ea985",
		"aarch64-unknown-linux-musl": "97b97d87eea075c5cb7709c7f6156a451622a7667953ecda40e0276637196f3f",
		"x86_64-apple-darwin":        "6a2be05a75ecb88f92baf3e6988ce6efbe1d68341b68dac3ae505c4b8bbce475",
		"aarch64-apple-darwin":       "7f4c49c80bae1d0b4e347acfcdf11faa3475d87ae5e65a5eb1261d3c358145ee",
	},
}

// enginesMissing reads the engines field npm publishes for pkg (pkg@version)
// and returns the runtimes it names that this machine lacks or has too old,
// as "node>=24.15.0" or "bun>=1.4.4". Engines it does not know, ranges other
// than >=, and a lookup that fails are not held against the install.
func enginesMissing(ctx context.Context, pkg string, env []string) []string {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "npm", "view", pkg, "engines", "--json")
	cmd.Env = env
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var engines map[string]string
	if json.Unmarshal(out, &engines) != nil {
		return nil
	}
	var missing []string
	for _, runtime := range []string{"node", "bun"} {
		want, ok := engines[runtime]
		if !ok {
			continue
		}
		min, ok := strings.CutPrefix(strings.TrimSpace(want), ">=")
		if !ok || strings.ContainsAny(min, " |<") {
			continue
		}
		min = strings.TrimSpace(min)
		have := ""
		if bin := lookPathIn(runtime, env); bin != "" {
			vctx, vcancel := context.WithTimeout(ctx, 5*time.Second)
			c := exec.CommandContext(vctx, bin, "--version")
			c.Env = env
			c.WaitDelay = time.Second
			if b, err := c.Output(); err == nil {
				have = strings.TrimSpace(string(b))
			}
			vcancel()
		}
		if !engineSatisfied(have, min) {
			missing = append(missing, runtime+">="+min)
		}
	}
	return missing
}

// engineSatisfied reports have >= min for an engines bound, which may name
// a major version alone (">=20").
func engineSatisfied(have, min string) bool {
	if !strings.Contains(min, ".") {
		min += ".0"
	}
	return versionAtLeast(have, min)
}

// AgentInstallNeeds lists the commands InstallAgent needs on PATH before it
// can install the agent's default version on linux/amd64 ("a|b" is
// either), for display. The node or bun version an npm package's engines
// field asks for is checked at install time and not listed here.
func AgentInstallNeeds(name string) []string {
	h, ok := All[name]
	if !ok {
		return nil
	}
	v := defaultInstallVersion(h)
	if h.Name == "cursor" || v == "" {
		v = "2026.01.01-0000000" // cursor installs by build id; any one plans the same
		if h.Name != "cursor" {
			v = "1.0.0"
		}
	}
	plan, reason := planInstall(h, v, "/home/user", "linux", "amd64")
	if reason != "" {
		return nil
	}
	var needs []string
	for _, n := range plan.needs {
		if n != "python3 -m pip" {
			needs = append(needs, n)
		} else {
			needs = append(needs, "pip")
		}
	}
	return needs
}
