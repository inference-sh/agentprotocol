package runner

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/inference-sh/agentprotocol/harness"
)

// SetAgentVersion makes the run install exactly this version of the agent
// instead of the latest one its InstallCmd fetches. Empty keeps the latest.
func (r *TestRunner) SetAgentVersion(v string) {
	r.agentVersion = v
}

// PinnedInstallCmd is harness.PinnedInstallCmd: the command that installs
// version of h, derived from the registry's InstallCmd.
func PinnedInstallCmd(h harness.Harness, version string) ([]string, error) {
	return harness.PinnedInstallCmd(h, version)
}

// cursorBuildInRe finds a cursor build id inside a --version line.
var cursorBuildInRe = regexp.MustCompile(`[0-9]{4}\.[0-9]{2}\.[0-9]{2}-[0-9a-f]{7}`)

// installPinned installs r.agentVersion, whatever is on PATH, and fails the
// binary check when the installed agent reports another version.
func (r *TestRunner) installPinned() {
	cmdline, err := PinnedInstallCmd(r.harness, r.agentVersion)
	if err != nil {
		r.fail("binary", "--agent-version "+r.agentVersion+": "+err.Error())
		return
	}
	fmt.Printf("  … installing %s %s: %s\n", r.harness.Binary, r.agentVersion, strings.Join(cmdline, " "))
	cmd := exec.Command(cmdline[0], cmdline[1:]...)
	cmd.Env = os.Environ()
	if out, err := cmd.CombinedOutput(); err != nil {
		r.fail("binary", fmt.Sprintf("install %s %s: %v\n%s", r.harness.Binary, r.agentVersion, err, string(out)))
		return
	}
	for _, d := range r.harness.InstallBinDirs {
		p := filepath.Join(r.home, d)
		if !strings.Contains(os.Getenv("PATH"), p) {
			os.Setenv("PATH", p+":"+os.Getenv("PATH"))
		}
	}
	if _, err := exec.LookPath(r.harness.Binary); err != nil {
		r.fail("binary", r.harness.Binary+" not found after install")
		return
	}
	r.detectVersion()
	if r.result.Version != "" {
		if !sameVersion(r.result.Version, r.agentVersion) {
			r.fail("binary", fmt.Sprintf("asked for %s %s, installed %s reports %q", r.harness.Name, r.agentVersion, r.harness.Binary, r.result.Version))
			return
		}
	}
	r.pass("binary", fmt.Sprintf("%s %s installed", r.harness.Binary, r.agentVersion))
	r.checkDetection()
	r.runPostInstall()
}

var dottedRe = regexp.MustCompile(`\d+(?:\.\d+)+`)

// sameVersion reports whether the first dotted numbers in what an agent's
// --version printed and in the version asked for are the same version:
// "Hermes Agent v0.14.0 (2026.5.1)" and "0.14.0", "2026.05.16-0338208" and
// "2026.05.16-0338208". Components compare numerically, a missing one as 0.
func sameVersion(printed, want string) bool {
	a, b := dottedRe.FindString(printed), dottedRe.FindString(want)
	if a == "" || b == "" {
		return false
	}
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			return false
		}
	}
	return true
}

// PinnableVersion is the version to pass PinnedInstallCmd for an agent whose
// --version printed printed: the first dotted number, or cursor's build
// id. ok is false when printed holds no version or h has no way to
// install a chosen one.
func PinnableVersion(h harness.Harness, printed string) (string, bool) {
	v := harness.ParseVersion(printed)
	if h.Name == "cursor" {
		v = cursorBuildInRe.FindString(printed)
	}
	if v == "" {
		return "", false
	}
	if _, err := PinnedInstallCmd(h, v); err != nil {
		return "", false
	}
	return v, true
}

// stableRe is a release version with no prerelease or platform suffix, the
// kind npm's latest tag names: codex also publishes 0.169.0-linux-x64.
var stableRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// SettledVersion is the version to install instead of latest when releases
// younger than minAge are not trusted yet: latest itself once it is that
// old, otherwise the most recently published stable version that is. npm
// publishes a package's main version before its platform binaries (codex
// 0.168.0 on 2026-11-13: 04:00:31 and 04:04:46), and an install between the
// two cannot run. times is npm's publish time per version; ok is false when
// no stable version is old enough.
func SettledVersion(times map[string]time.Time, latest string, now time.Time, minAge time.Duration) (string, bool) {
	cutoff := now.Add(-minAge)
	if t, ok := times[latest]; ok && !t.After(cutoff) {
		return latest, true
	}
	best, bestT := "", time.Time{}
	for v, t := range times {
		if stableRe.MatchString(v) && !t.After(cutoff) && t.After(bestT) {
			best, bestT = v, t
		}
	}
	return best, best != ""
}
