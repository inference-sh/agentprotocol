package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestPlanInstallPerUser(t *testing.T) {
	home := "/home/maku"
	cases := []struct {
		agent, version, goos, goarch string
		wantArgv                     []string // prefix
		wantNeeds                    []string
		wantReason                   InstallReason
	}{
		{agent: "claude", version: "2.1.323", goos: "linux", goarch: "amd64",
			wantArgv: []string{"sh", "-c"}, wantNeeds: []string{"curl", "bash"}},
		{agent: "claude", version: "2.1.323", goos: "windows", goarch: "amd64", wantReason: InstallUnsupportedPlatform},
		{agent: "codex", version: "0.169.0", goos: "linux", goarch: "arm64",
			wantArgv: []string{"sh", "-c"}, wantNeeds: []string{"curl", "tar", "sha256sum|shasum"}},
		{agent: "codex", version: "0.1.0", goos: "linux", goarch: "amd64", wantReason: InstallNoChecksum},
		{agent: "codex", version: "0.169.0", goos: "linux", goarch: "386", wantReason: InstallUnsupportedPlatform},
		{agent: "gemini", version: "1.2.3", goos: "linux", goarch: "amd64",
			wantArgv: []string{"npm", "install", "-g", "--prefix", "/home/maku/.local", "@google/gemini-cli@1.2.3"}, wantNeeds: []string{"node", "npm"}},
		{agent: "pi", version: "0.87.1", goos: "darwin", goarch: "arm64",
			wantArgv: []string{"npm", "install", "-g", "--prefix", "/home/maku/.local", "--ignore-scripts", "@earendil-works/pi-coding-agent@0.87.1"}},
		{agent: "hermes", version: "0.19.0", goos: "linux", goarch: "amd64",
			wantArgv: []string{"python3", "-m", "pip", "install", "--user", "--break-system-packages", "hermes-agent[acp,mcp]==0.19.0"}},
		{agent: "goose", version: "1.64.0", goos: "linux", goarch: "amd64", wantArgv: []string{"sh", "-c"}},
		{agent: "goose", version: "1.64.0", goos: "linux", goarch: "arm64", wantReason: InstallUnsupportedPlatform},
		{agent: "cursor", version: "2026.12.23", goos: "linux", goarch: "amd64", wantReason: InstallNotPinnable},
		{agent: "cursor", version: "2026.12.29-c9d2c23", goos: "linux", goarch: "amd64", wantArgv: []string{"sh", "-c"}},
		{agent: "claude", version: "2.1.323; rm -rf ~", goos: "linux", goarch: "amd64", wantReason: InstallInvalidVersion},
		{agent: "claude", version: "$(id)", goos: "linux", goarch: "amd64", wantReason: InstallInvalidVersion},
		{agent: "codex", version: "0.169.0\n", goos: "linux", goarch: "amd64", wantReason: InstallInvalidVersion},
	}
	for _, c := range cases {
		plan, reason := planInstall(All[c.agent], c.version, home, c.goos, c.goarch)
		if reason != c.wantReason {
			t.Errorf("%s %q %s/%s: reason %q, want %q", c.agent, c.version, c.goos, c.goarch, reason, c.wantReason)
			continue
		}
		if reason != "" {
			continue
		}
		if len(plan.argv) < len(c.wantArgv) || strings.Join(plan.argv[:len(c.wantArgv)], " ") != strings.Join(c.wantArgv, " ") {
			t.Errorf("%s: argv %q, want prefix %q", c.agent, plan.argv, c.wantArgv)
		}
		if c.wantNeeds != nil && strings.Join(plan.needs, ",") != strings.Join(c.wantNeeds, ",") {
			t.Errorf("%s: needs %q, want %q", c.agent, plan.needs, c.wantNeeds)
		}
	}
}

// The version reaches the installer scripts only as a positional argument.
func TestPlanInstallVersionIsAnArgument(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		plan, reason := planInstall(All[agent], defaultInstallVersion(All[agent]), "/h", "linux", "amd64")
		if reason != "" {
			t.Fatalf("%s: %s", agent, reason)
		}
		if strings.Contains(plan.argv[2], defaultInstallVersion(All[agent])) {
			t.Errorf("%s: version is inside the script text: %q", agent, plan.argv[2])
		}
	}
}

func TestEveryAgentWithInstallCmdHasAPerUserPlan(t *testing.T) {
	for name, h := range All {
		if len(h.InstallCmd) == 0 {
			continue
		}
		v := defaultInstallVersion(h)
		if v == "" {
			continue
		}
		if name == "cursor" {
			v = "2026.05.16-0338208"
		}
		plan, reason := planInstall(h, v, "/home/u", "linux", "amd64")
		if reason != "" {
			t.Errorf("%s %s: %s", name, v, reason)
			continue
		}
		if strings.Join(plan.argv, " ") == strings.Join(h.InstallCmd, " ") && filepath.Base(h.InstallCmd[0]) == "npm" {
			t.Errorf("%s: per-user plan is the root npm -g install", name)
		}
	}
}

func TestCodexDefaultVersionHasChecksums(t *testing.T) {
	v := defaultInstallVersion(All["codex"])
	if v == "" {
		t.Fatal("no codex version with checksums inside the tested range")
	}
	for _, target := range []string{"x86_64-unknown-linux-musl", "aarch64-unknown-linux-musl"} {
		if len(codexSHA256[v][target]) != 64 {
			t.Errorf("codex %s %s: sha256 %q", v, target, codexSHA256[v][target])
		}
	}
}

func TestDefaultInstallVersionFallsBackToNewestChecksummed(t *testing.T) {
	h := All["codex"]
	saved := codexSHA256
	defer func() { codexSHA256 = saved; userInstallers["codex"] = withSums(userInstallers["codex"], saved) }()
	codexSHA256 = map[string]map[string]string{"0.160.0": {}, "0.165.0": {}, "0.999.0": {}, "0.1.0": {}}
	userInstallers["codex"] = withSums(userInstallers["codex"], codexSHA256)
	h.Tested = TestedVersions{Min: "0.156.1", Max: "0.170.0"}
	if got := defaultInstallVersion(h); got != "0.165.0" {
		t.Errorf("got %q, want 0.165.0", got)
	}
}

func withSums(u userInstaller, s map[string]map[string]string) userInstaller {
	u.sums = s
	return u
}

func TestInstalledIs(t *testing.T) {
	cases := []struct {
		printed, want string
		ok            bool
	}{
		{"2.1.323 (Claude Code)", "2.1.323", true},
		{"2.1.323 (Claude Code)", "2.1.3", false},
		{"codex-cli 0.169.0", "0.169.0", true},
		{"codex-cli 0.169.1", "0.169.0", false},
		{"2026.05.16-0338208", "2026.05.16-0338208", true},
		{"2026.05.16-0338208", "2026.05.16-033820", false},
		{"1.0.0-rc.10", "1.0.0-rc.1", false},
		{"", "1.0.0", false},
	}
	for _, c := range cases {
		if got := installedIs(c.printed, c.want); got != c.ok {
			t.Errorf("installedIs(%q, %q) = %v", c.printed, c.want, got)
		}
	}
}

// fakeAgent registers an agent whose installer is a shell script, for
// exercising install end to end without the network.
func fakeAgent(t *testing.T, script string, checksumExit int) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("installer scripts need sh")
	}
	name := "fake-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	All[name] = Harness{Name: name, Binary: "fakeagent", Tested: TestedVersions{Min: "1.0.0", Max: "1.2.3"}}
	userInstallers[name] = userInstaller{plan: func(h Harness, v, goos, goarch, _ string) (installPlan, InstallReason) {
		return installPlan{argv: []string{"sh", "-c", script, "sh", v}, needs: []string{"sh"}, binDir: ".local/bin", checksumExit: checksumExit}, ""
	}}
	t.Cleanup(func() { delete(All, name); delete(userInstallers, name) })
	return name
}

const writeAgent = `set -e; mkdir -p "$HOME/.local/bin"; printf '#!/bin/sh\necho "fakeagent %s"\n' "$1" > "$HOME/.local/bin/fakeagent"; chmod 755 "$HOME/.local/bin/fakeagent"`

func TestInstallAgentEndToEnd(t *testing.T) {
	name := fakeAgent(t, writeAgent, 0)
	home := t.TempDir()
	r, err := InstallAgent(context.Background(), name, AgentInstallOptions{Env: []string{"HOME=" + home}})
	if err != nil {
		t.Fatalf("install: %v (%+v)", err, r)
	}
	if r.Version != "1.2.3" || r.Binary != filepath.Join(home, ".local/bin/fakeagent") || r.BinDir != filepath.Join(home, ".local/bin") {
		t.Errorf("result %+v", r)
	}
	if r.Support == nil || r.Support.Level != Supported {
		t.Errorf("support %+v", r.Support)
	}
}

func TestInstallAgentReasons(t *testing.T) {
	home := t.TempDir()
	env := []string{"HOME=" + home}
	ctx := context.Background()

	if r, err := InstallAgent(ctx, "no-such-agent", AgentInstallOptions{}); r.Reason != InstallUnknownAgent || err == nil {
		t.Errorf("unknown: %+v %v", r, err)
	}
	name := fakeAgent(t, `exit 3`, 3)
	r, err := InstallAgent(ctx, name, AgentInstallOptions{Env: env})
	var ie *AgentInstallError
	if r.Reason != InstallChecksumMismatch || !errors.As(err, &ie) || ie.Reason != InstallChecksumMismatch {
		t.Errorf("checksum: %+v %v", r, err)
	}
	name = fakeAgent(t, `echo some output that must not reach the reason; exit 1`, 3)
	if r, _ := InstallAgent(ctx, name, AgentInstallOptions{Env: env}); r.Reason != InstallFailed {
		t.Errorf("failed: %+v", r)
	}
	name = fakeAgent(t, `true`, 0)
	if r, _ := InstallAgent(ctx, name, AgentInstallOptions{Env: env}); r.Reason != InstallNotFoundAfter {
		t.Errorf("not found: %+v", r)
	}
	name = fakeAgent(t, strings.Replace(writeAgent, `"$1"`, `9.9.9`, 1), 0)
	if r, _ := InstallAgent(ctx, name, AgentInstallOptions{Env: env}); r.Reason != InstallVersionMismatch || r.Version != "9.9.9" {
		t.Errorf("mismatch: %+v", r)
	}
	if r, _ := InstallAgent(ctx, name, AgentInstallOptions{Env: env, Version: "1.0; id"}); r.Reason != InstallInvalidVersion {
		t.Errorf("invalid: %+v", r)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	name = fakeAgent(t, writeAgent, 0)
	if r, _ := InstallAgent(cctx, name, AgentInstallOptions{Env: env}); r.Reason != InstallCancelled {
		t.Errorf("cancelled: %+v", r)
	}
}

func TestInstallAgentMissingPrereq(t *testing.T) {
	name := fakeAgent(t, writeAgent, 0)
	userInstallers[name] = userInstaller{plan: func(h Harness, v, goos, goarch, _ string) (installPlan, InstallReason) {
		return installPlan{argv: []string{"true"}, needs: []string{"definitely-not-a-command-xyz", "sh"}, binDir: ".local/bin"}, ""
	}}
	r, _ := InstallAgent(context.Background(), name, AgentInstallOptions{Env: []string{"HOME=" + t.TempDir()}})
	if r.Reason != InstallMissingPrereq || strings.Join(r.Missing, ",") != "definitely-not-a-command-xyz" {
		t.Errorf("%+v", r)
	}
	if r := AgentInstallable(context.Background(), name, "HOME="+t.TempDir()); r.Reason != InstallMissingPrereq {
		t.Errorf("installable: %+v", r)
	}
}

// Concurrent installs of one agent for one user run one at a time.
func TestInstallAgentSerialises(t *testing.T) {
	marker := t.TempDir()
	script := `set -e; if ! mkdir "` + marker + `/busy" 2>/dev/null; then echo overlap; exit 7; fi; sleep 0.3; rmdir "` + marker + `/busy"; ` + writeAgent
	name := fakeAgent(t, script, 0)
	home := t.TempDir()
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = InstallAgent(context.Background(), name, AgentInstallOptions{Env: []string{"HOME=" + home}})
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("install %d: %v", i, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".local/bin/fakeagent")); err != nil {
		t.Error(err)
	}
}

func TestCodexGivenChecksum(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	if _, reason := planInstallSum(All["codex"], "0.999.0", "/h", "linux", "amd64", ""); reason != InstallNoChecksum {
		t.Errorf("no sum: %s", reason)
	}
	plan, reason := planInstallSum(All["codex"], "0.999.0", "/h", "linux", "amd64", sum)
	if reason != "" || plan.argv[len(plan.argv)-1] != sum {
		t.Errorf("given sum: %s %q", reason, plan.argv)
	}
	if _, reason := planInstallSum(All["codex"], "0.999.0", "/h", "linux", "amd64", "nothex"); reason != InstallNoChecksum {
		t.Errorf("bad sum: %s", reason)
	}
	// A pinned sum wins over a given one.
	plan, _ = planInstallSum(All["codex"], "0.169.0", "/h", "linux", "amd64", sum)
	if plan.argv[len(plan.argv)-1] != codexSHA256["0.169.0"]["x86_64-unknown-linux-musl"] {
		t.Errorf("pinned sum lost: %q", plan.argv)
	}
}

func TestEngineSatisfied(t *testing.T) {
	cases := []struct {
		have, min string
		ok        bool
	}{
		{"v24.24.0", "20", true},
		{"v24.24.0", "24.15.0", true},
		{"v22.12.0", "22.19.0", false},
		{"1.4.4", "1.4.4", true},
		{"", "20", false},
	}
	for _, c := range cases {
		if engineSatisfied(c.have, c.min) != c.ok {
			t.Errorf("engineSatisfied(%q, %q) != %v", c.have, c.min, c.ok)
		}
	}
}
