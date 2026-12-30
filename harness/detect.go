package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

func npmPackageName(name string) string {
	h, ok := All[name]
	if !ok {
		return ""
	}
	if len(h.InstallCmd) >= 4 && h.InstallCmd[0] == "npm" && h.InstallCmd[1] == "install" {
		return h.InstallCmd[len(h.InstallCmd)-1]
	}
	return ""
}

// Probe identifies which detection strategy found evidence of a harness.
type Probe string

const (
	ProbeConfigDir  Probe = "config-dir"  // ~/.claude/, ~/.codex/ etc. exist — harness was used here
	ProbePathLookup Probe = "path-lookup" // binary found via exec.LookPath (in PATH)
	ProbeKnownPath  Probe = "known-path"  // binary at well-known install location (not in PATH)
	ProbePackageReg Probe = "package-reg" // found in npm/pip global package list
	ProbeEnvVar     Probe = "env-var"     // environment variable set (running inside this agent)
)

// DetectResult describes a detected harness installation.
type DetectResult struct {
	Name      string
	Binary    string  // resolved binary path
	Version   string  // from --version
	ConfigDir string  // detected config directory
	Probes    []Probe // which strategies matched, in order of detection
}

func (r DetectResult) Found() bool        { return len(r.Probes) > 0 }
func (r DetectResult) Installed() bool    { return r.Binary != "" || r.HasProbe(ProbePackageReg) }
func (r DetectResult) IsInstalled() bool  { return r.Installed() }
func (r DetectResult) Configured() bool   { return r.HasProbe(ProbeConfigDir) }
func (r DetectResult) IsConfigured() bool { return r.Configured() }

func (r DetectResult) IsEnvironment() bool {
	for _, p := range r.Probes {
		if p == ProbeEnvVar {
			return true
		}
	}
	return false
}

func (r DetectResult) HasProbe(p Probe) bool {
	for _, m := range r.Probes {
		if m == p {
			return true
		}
	}
	return false
}

// --- Strategy registry ---

// strategy is a detection function that may add probes and binary info to a result.
type strategy struct {
	Name string
	Run  func(name, binary, home string, r *DetectResult)
}

var strategies = []strategy{
	{"config-dir", probeConfigDir},
	{"path-lookup", probePathLookup},
	{"known-path", probeKnownPath},
	{"package-reg", probePackageReg},
	{"env-var", probeEnvVar},
}

// DetectConfigDirsFor is detectConfigDirs, exported so a consumer can show
// what a detection claim rests on.
func DetectConfigDirsFor(name string) []string { return detectConfigDirs(name) }

// detectConfigDirs returns config directories to probe for detection.
func detectConfigDirs(name string) []string {
	h, ok := All[name]
	if !ok {
		return nil
	}
	if len(h.DetectConfigDirs) > 0 {
		return h.DetectConfigDirs
	}
	d := h.HookConfigDir
	if d == "" {
		return nil
	}
	// The hook directory's first segment usually names the agent (.claude,
	// .gemini), but not when it sits under a shared root: opencode's
	// .config/opencode/plugins truncated to ".config", so every machine with
	// a ~/.config — which is every Linux and macOS machine — reported
	// opencode as installed. Under a shared root, keep the segment that
	// actually names the agent.
	segs := strings.Split(d, "/")
	if len(segs) > 1 && sharedConfigRoots[segs[0]] {
		return []string{strings.Join(segs[:2], "/")}
	}
	return []string{segs[0]}
}

// sharedConfigRoots are directories many programs share, so their existence
// says nothing about any one agent.
var sharedConfigRoots = map[string]bool{
	".config": true,
	".local":  true,
	".cache":  true,
}

var wellKnownBinDirs = []string{
	".local/bin",
	".npm-global/bin",
	".grok/bin",
	".cargo/bin",
}

// --- Public API ---

// KnownNames returns the names of all agents in the registry.
func KnownNames() []string {
	names := make([]string, 0, len(All))
	for name := range All {
		names = append(names, name)
	}
	return names
}

// DetectAll runs detection for every known agent, in parallel, and returns
// the results sorted by name. Each agent's version check is bounded by
// VersionTimeout, so one binary that stalls cannot hold the rest up.
func DetectAll() []DetectResult {
	home, _ := os.UserHomeDir()
	names := KnownNames()
	sort.Strings(names)
	results := make([]DetectResult, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = runDetection(name, All[name].Binary, home)
		}()
	}
	wg.Wait()
	return results
}

// DetectInstalled returns results only for agents that are installed or configured.
func DetectInstalled() []DetectResult {
	var found []DetectResult
	for _, r := range DetectAll() {
		if r.Installed() || r.Configured() {
			found = append(found, r)
		}
	}
	return found
}

// Deprecated: use DetectOne.
func Detect(name string) DetectResult { return DetectOne(name) }

func DetectOne(name string) DetectResult {
	h, ok := All[name]
	if !ok {
		return DetectResult{Name: name}
	}
	home, _ := os.UserHomeDir()
	return runDetection(name, h.Binary, home)
}

func runDetection(name, binary, home string) DetectResult {
	r := DetectResult{Name: name}

	for _, s := range strategies {
		s.Run(name, binary, home, &r)
	}

	if r.Binary != "" {
		r.Version = getVersion(r.Binary)
	}

	return r
}

// --- Strategy implementations ---

// probeConfigDir checks for config directory existence.
// Most reliable signal — if ~/.claude/ exists, claude has been run on this machine.
// No exec, no PATH dependency, cross-platform.
func probeConfigDir(name, _, home string, r *DetectResult) {
	dirs := detectConfigDirs(name)
	if len(dirs) == 0 || home == "" {
		return
	}
	for _, d := range dirs {
		full := filepath.Join(home, d)
		if info, err := os.Stat(full); err == nil && info.IsDir() {
			r.ConfigDir = full
			r.Probes = append(r.Probes, ProbeConfigDir)
			return
		}
	}
}

// probePathLookup uses exec.LookPath to find the binary in PATH.
// Cross-platform (works on Windows, Linux, macOS). Confirms current installation.
func probePathLookup(_, binary, _ string, r *DetectResult) {
	if r.Binary != "" {
		return
	}
	if path, err := exec.LookPath(binary); err == nil {
		r.Binary = path
		r.Probes = append(r.Probes, ProbePathLookup)
	}
}

// probeKnownPath checks well-known install directories that may not be in PATH.
// Catches npm global installs, pip --user installs, cargo installs, and
// harness-specific directories (e.g. ~/.grok/bin/).
func probeKnownPath(name, binary, home string, r *DetectResult) {
	if r.Binary != "" || home == "" {
		return
	}
	dirs := wellKnownBinDirs
	if h, ok := All[name]; ok {
		dirs = append(append([]string(nil), wellKnownBinDirs...), h.InstallBinDirs...)
	}
	for _, dir := range dirs {
		candidate := filepath.Join(home, dir, binary)
		if _, err := os.Stat(candidate); err == nil {
			r.Binary = candidate
			r.Probes = append(r.Probes, ProbeKnownPath)
			return
		}
	}
}

// probePackageReg queries the npm global package list.
// Catches npm-installed packages regardless of PATH configuration.
// Uses a cached single call to `npm list -g --json`.
func probePackageReg(name, _, _ string, r *DetectResult) {
	if r.Binary != "" {
		return
	}
	pkg := npmPackageName(name)
	if pkg == "" {
		return
	}
	if npmHasGlobal(pkg) {
		r.Probes = append(r.Probes, ProbePackageReg)
	}
}

// probeEnvVar checks for environment variables that agents set at runtime.
// Only matches when belt is running INSIDE an agent (e.g. from a hook script).
// Not useful for interactive detection, but confirms the calling agent.
func probeEnvVar(name, _, _ string, r *DetectResult) {
	h, ok := All[name]
	if !ok {
		return
	}
	for _, v := range h.DetectEnvVars {
		if os.Getenv(v) != "" {
			r.Probes = append(r.Probes, ProbeEnvVar)
			return
		}
	}
}

// --- Helpers ---

// VersionTimeout bounds each agent's `--version` during detection. Most
// answer in under a second; a binary that waits on stdin, a network check or
// an update prompt would otherwise hang whoever is detecting.
var VersionTimeout = 3 * time.Second

// npmListTimeout bounds the one `npm list -g` detection makes.
var npmListTimeout = 10 * time.Second

func getVersion(binary string) string { return getVersionWithin(binary, VersionTimeout) }

// getVersionWithin is getVersion with its own bound.
func getVersionWithin(binary string, d time.Duration) string {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	stdout, stderr, err := boundedOutput(ctx, binary, "--version")
	if err != nil {
		return ""
	}
	return versionLine(stdout, stderr)
}

// versionLine picks the version out of a --version run: the first line that
// holds a version, stdout before stderr, else stdout's first line, else
// stderr's. Taking the first line of the combined output reported a warning
// as the version: codex prints one on stderr when its home is under /tmp.
func versionLine(stdout, stderr []byte) string {
	var first []string
	for _, out := range [][]byte{stdout, stderr} {
		var top string
		for _, line := range strings.Split(string(out), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if top == "" {
				top = line
			}
			if ParseVersion(line) != "" {
				return line
			}
		}
		first = append(first, top)
	}
	if first[0] != "" {
		return first[0]
	}
	return first[1]
}

// boundedOutput runs a command with no stdin and returns its stdout and
// stderr, killing it when ctx ends. WaitDelay covers a child that exits but
// leaves a grandchild holding the output pipe open, which would otherwise
// block the read past the deadline.
func boundedOutput(ctx context.Context, name string, args ...string) (stdout, stderr []byte, err error) {
	var o, e bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = &o, &e
	cmd.WaitDelay = 500 * time.Millisecond
	err = cmd.Run()
	return o.Bytes(), e.Bytes(), err
}

var (
	npmGlobalOnce  sync.Once
	npmGlobalCache map[string]bool
)

func npmHasGlobal(pkg string) bool {
	npmGlobalOnce.Do(func() {
		npmGlobalCache = make(map[string]bool)
		ctx, cancel := context.WithTimeout(context.Background(), npmListTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, "npm", "list", "-g", "--depth=0", "--json")
		cmd.WaitDelay = 500 * time.Millisecond
		out, err := cmd.Output()
		if err != nil && len(out) == 0 {
			return
		}
		var result struct {
			Dependencies map[string]any `json:"dependencies"`
		}
		if json.Unmarshal(out, &result) == nil {
			for k := range result.Dependencies {
				npmGlobalCache[k] = true
			}
		}
	})
	return npmGlobalCache[pkg]
}
