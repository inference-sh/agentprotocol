package harness

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// PinnedInstallCmd is the command that installs version of h, derived from
// the registry's InstallCmd by install mechanism:
//
//   - npm: the package becomes pkg@version.
//   - pip: the requirement becomes pkg==version.
//   - an installer script: per agent, in pinnedInstallers.
//
// An agent whose mechanism has no way to select a version is an error that
// says so; the run then fails instead of testing the latest under the
// pinned version's name.
func PinnedInstallCmd(h Harness, version string) ([]string, error) {
	if version == "" {
		return nil, fmt.Errorf("no version given")
	}
	if strings.ContainsAny(version, " \t\n'\"`$;&|<>\\") {
		return nil, fmt.Errorf("version %q has characters no release version has", version)
	}
	cmd := h.InstallCmd
	if len(cmd) == 0 {
		return nil, fmt.Errorf("%s has no install command", h.Name)
	}
	if f, ok := pinnedInstallers[h.Name]; ok {
		return f(h, version)
	}
	switch filepath.Base(cmd[0]) {
	case "npm":
		out := append([]string(nil), cmd...)
		pkg := out[len(out)-1]
		if strings.HasPrefix(pkg, "-") {
			return nil, fmt.Errorf("%s: npm install command %q does not end in a package", h.Name, strings.Join(cmd, " "))
		}
		out[len(out)-1] = pkg + "@" + version
		return out, nil
	case "pip", "pip3":
		out := append([]string(nil), cmd...)
		pkg := out[len(out)-1]
		if strings.HasPrefix(pkg, "-") {
			return nil, fmt.Errorf("%s: pip install command %q does not end in a package", h.Name, strings.Join(cmd, " "))
		}
		out[len(out)-1] = pkg + "==" + version
		return out, nil
	}
	return nil, fmt.Errorf("%s installs with %q, which has no way to select a version, and harness-test has no pinned installer for it",
		h.Name, strings.Join(cmd, " "))
}

// cursorBuildRe is a cursor-agent build id: the date version and the
// commit, as the download URLs and `cursor-agent --version` spell it.
var cursorBuildRe = regexp.MustCompile(`^[0-9]{4}\.[0-9]{2}\.[0-9]{2}-[0-9a-f]{7}$`)

// pinnedInstallers install a given version of the agents that install with
// a script.
var pinnedInstallers = map[string]func(Harness, string) ([]string, error){
	// https://cursor.com/install is generated per release with the build id
	// written into it (downloads.cursor.com/lab/<build>/<os>/<arch>/
	// agent-cli-package.tar.gz, ~/.local/share/cursor-agent/versions/<build>).
	// Every published build stays downloadable, so the script is fetched and
	// its build id replaced.
	"cursor": func(h Harness, v string) ([]string, error) {
		if !cursorBuildRe.MatchString(v) {
			return nil, fmt.Errorf("cursor versions are build ids like 2026.05.16-0338208 (date and commit, as `cursor-agent --version` prints them), got %q", v)
		}
		return []string{"sh", "-c", `set -e; s=$(curl -fsSL https://cursor.com/install); ` +
			`echo "$s" | grep -Eq '[0-9]{4}\.[0-9]{2}\.[0-9]{2}-[0-9a-f]{7}' || { echo "cursor's installer names no build id to replace" >&2; exit 1; }; ` +
			`echo "$s" | sed -E 's/[0-9]{4}\.[0-9]{2}\.[0-9]{2}-[0-9a-f]{7}/` + v + `/g' | bash`}, nil
	},
	// x.ai's installer takes the version as its first argument.
	"grok": func(h Harness, v string) ([]string, error) {
		return []string{"sh", "-c", "curl -fsSL https://x.ai/cli/install.sh | bash -s " + v}, nil
	},
	// Kiro's installer only fetches stable/latest; each release's zip is at
	// stable/<version>/, holding the same install.sh the installer runs.
	// There is no per-version manifest (stable/<version>/manifest.json is
	// 403), so the zip's checksum is not verified.
	"kiro": func(h Harness, v string) ([]string, error) {
		return []string{"sh", "-c", `set -e; d=$(mktemp -d); ` +
			`curl -fsSL -o "$d/k.zip" "https://prod.download.cli.kiro.dev/stable/` + v + `/kirocli-$(uname -m)-linux.zip"; ` +
			`unzip -q "$d/k.zip" -d "$d"; KIRO_CLI_SKIP_SETUP=1 "$d/kirocli/install.sh"; rm -rf "$d"`}, nil
	},
	// goose installs the GitHub release tagged stable; releases are also
	// tagged v<version>.
	"goose": func(h Harness, v string) ([]string, error) {
		out := append([]string(nil), h.InstallCmd...)
		last := out[len(out)-1]
		if !strings.Contains(last, "/releases/download/stable/") {
			return nil, fmt.Errorf("goose's install command no longer downloads the stable release: %q", last)
		}
		out[len(out)-1] = strings.Replace(last, "/releases/download/stable/", "/releases/download/v"+strings.TrimPrefix(v, "v")+"/", 1)
		return out, nil
	},
}
