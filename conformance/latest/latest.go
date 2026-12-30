// Package latest finds an agent's newest release, so the nightly can check
// install and sign-in on it before inference raises the tested version.
// It is test-suite code: harness.InstallAgent itself only installs versions
// a caller names, and offers the tested one by default.
package latest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/inference-sh/agentprotocol/harness"
)

// Release is an agent's newest release.
type Release struct {
	Version string `json:"version"`
	// SHA256 is the vendor's digest for the download harness.InstallAgent
	// checks (codex's GitHub release asset for this platform), "" when the
	// agent's installer checks its own download or none is published.
	SHA256 string `json:"sha256,omitempty"`
	Source string `json:"source"`
}

// ErrUnknown is Resolve's error for an agent whose newest release this
// package cannot look up.
var ErrUnknown = errors.New("latest: no way to look up this agent's newest release")

var client = &http.Client{Timeout: 20 * time.Second}

// Resolve looks up the newest release of h.
func Resolve(ctx context.Context, h harness.Harness) (Release, error) {
	switch h.Name {
	case "claude":
		return npm(ctx, "@anthropic-ai/claude-code")
	case "codex":
		return codex(ctx)
	case "goose":
		var rel struct {
			Tag string `json:"tag_name"`
		}
		if err := getJSON(ctx, "https://api.github.com/repos/aaif-goose/goose/releases/latest", &rel); err != nil {
			return Release{}, err
		}
		return Release{Version: strings.TrimPrefix(rel.Tag, "v"), Source: "GitHub aaif-goose/goose releases/latest"}, nil
	case "cursor":
		// The installer is generated per release with the build id in it.
		body, err := get(ctx, "https://cursor.com/install")
		if err != nil {
			return Release{}, err
		}
		v := regexp.MustCompile(`[0-9]{4}\.[0-9]{2}\.[0-9]{2}-[0-9a-f]{7}`).FindString(string(body))
		if v == "" {
			return Release{}, fmt.Errorf("latest: cursor's installer names no build id")
		}
		return Release{Version: v, Source: "https://cursor.com/install"}, nil
	}
	if len(h.InstallCmd) > 0 {
		pkg := h.InstallCmd[len(h.InstallCmd)-1]
		switch filepath.Base(h.InstallCmd[0]) {
		case "npm":
			return npm(ctx, pkg)
		case "pip", "pip3":
			if i := strings.IndexAny(pkg, "[=<>"); i >= 0 {
				pkg = pkg[:i]
			}
			var p struct {
				Info struct {
					Version string `json:"version"`
				} `json:"info"`
			}
			if err := getJSON(ctx, "https://pypi.org/pypi/"+pkg+"/json", &p); err != nil {
				return Release{}, err
			}
			return Release{Version: p.Info.Version, Source: "PyPI " + pkg}, nil
		}
	}
	return Release{}, ErrUnknown
}

func npm(ctx context.Context, pkg string) (Release, error) {
	var p struct {
		Version string `json:"version"`
	}
	if err := getJSON(ctx, "https://registry.npmjs.org/"+pkg+"/latest", &p); err != nil {
		return Release{}, err
	}
	return Release{Version: p.Version, Source: "npm " + pkg + "@latest"}, nil
}

// codex reads the GitHub release marked latest and its asset digest for
// this platform's musl build.
func codex(ctx context.Context) (Release, error) {
	var rel struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name   string `json:"name"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := getJSON(ctx, "https://api.github.com/repos/openai/codex/releases/latest", &rel); err != nil {
		return Release{}, err
	}
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	want := "codex-" + arch + "-unknown-linux-musl.tar.gz"
	r := Release{Version: strings.TrimPrefix(rel.Tag, "rust-v"), Source: "GitHub openai/codex releases/latest"}
	for _, a := range rel.Assets {
		if a.Name == want {
			r.SHA256 = strings.TrimPrefix(a.Digest, "sha256:")
		}
	}
	if r.SHA256 == "" {
		return r, fmt.Errorf("latest: codex %s has no digest for %s", r.Version, want)
	}
	return r, nil
}

func getJSON(ctx context.Context, url string, v any) error {
	body, err := get(ctx, url)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

func get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(url, "https://api.github.com/") {
		req.Header.Set("Accept", "application/vnd.github+json")
		if tok := os.Getenv("GH_TOKEN"); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("latest: %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}
