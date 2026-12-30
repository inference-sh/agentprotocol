// Command userinstall checks harness.InstallAgent the way a cloud computer
// uses it: run as an ordinary user with no root and no sudo, it installs an
// agent, then checks that detection finds it from a service's bare PATH and
// that the binary runs. The nightly runs it in plain Ubuntu images.
//
//	userinstall --agent claude                  the tested version
//	userinstall --agent claude --newest         the vendor's newest release
//	userinstall --agent claude --json out.json  also write the result
//
// A machine without what the agent needs first (node, python) is a result,
// missing_prerequisite, and exits 0; so is a newest release that cannot be
// looked up (couldnt_check). Anything else that fails exits 1.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/inference-sh/agentprotocol/conformance/latest"
	"github.com/inference-sh/agentprotocol/harness"
)

// Result is one install check, as the nightly report reads it.
type Result struct {
	Agent   string   `json:"agent"`
	Track   string   `json:"track"` // tested | newest
	Version string   `json:"version,omitempty"`
	Image   string   `json:"image,omitempty"`
	Outcome string   `json:"outcome"` // ok | missing_prerequisite | couldnt_check | failed
	Reason  string   `json:"reason,omitempty"`
	Missing []string `json:"missing,omitempty"`
	Seconds int      `json:"seconds,omitempty"`
	At      string   `json:"at"`
}

func main() {
	agent := flag.String("agent", "", "agent to install")
	newest := flag.Bool("newest", false, "install the vendor's newest release instead of the tested version")
	out := flag.String("json", "", "write the result to this file")
	image := flag.String("image", os.Getenv("IMAGE"), "image name to record")
	flag.Parse()
	if *agent == "" {
		fmt.Fprintln(os.Stderr, "usage: userinstall --agent <name> [--newest] [--json file]")
		os.Exit(2)
	}
	res := Result{Agent: *agent, Track: "tested", Image: *image, At: time.Now().UTC().Format(time.RFC3339)}
	if *newest {
		res.Track = "newest"
	}
	code := run(&res, *newest)
	if *out != "" {
		b, _ := json.MarshalIndent(res, "", "  ")
		if err := os.WriteFile(*out, append(b, '\n'), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	show("result", res)
	os.Exit(code)
}

func run(res *Result, newest bool) int {
	if os.Geteuid() == 0 {
		res.Outcome, res.Reason = "failed", "runs_as_root"
		return 1
	}
	opts := harness.AgentInstallOptions{Log: os.Stderr}
	if newest {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		rel, err := latest.Resolve(ctx, harness.All[res.Agent])
		cancel()
		if err != nil {
			fmt.Fprintln(os.Stderr, "newest:", err)
			res.Outcome, res.Reason = "couldnt_check", "newest_unknown"
			return 0
		}
		opts.Version, opts.SHA256 = rel.Version, rel.SHA256
		res.Version = rel.Version
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	start := time.Now()
	r, err := harness.InstallAgent(ctx, res.Agent, opts)
	res.Seconds = int(time.Since(start).Seconds())
	show("install", r)
	if r.Version != "" {
		res.Version = r.Version
	}
	if err != nil {
		res.Outcome, res.Reason, res.Missing = "failed", string(r.Reason), r.Missing
		switch r.Reason {
		case harness.InstallMissingPrereq:
			// The machine lacks what the agent needs first: a result.
			res.Outcome = "missing_prerequisite"
			return 0
		case harness.InstallNotPinnable, harness.InstallNoChecksum:
			// This version cannot be installed by number: say so, and do
			// not fail the night for it.
			res.Outcome = "couldnt_check"
			return 0
		}
		return 1
	}

	// A service's PATH: the per-user bin directory is not on it. Detection's
	// --version bound is for many agents at once; one just installed may
	// start slowly.
	os.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	harness.VersionTimeout = 20 * time.Second
	d := harness.DetectOne(res.Agent)
	show("detect", d)
	if d.Binary != r.Binary || harness.ParseVersion(d.Version) != harness.ParseVersion(r.Version) {
		res.Outcome, res.Reason = "failed", "not_detected"
		return 1
	}
	// Installing again over itself must leave a working binary.
	if r2, err := harness.InstallAgent(ctx, res.Agent, harness.AgentInstallOptions{Version: r.Version, SHA256: opts.SHA256, Log: os.Stderr}); err != nil {
		show("reinstall", r2)
		res.Outcome, res.Reason = "failed", "reinstall_"+string(r2.Reason)
		return 1
	}
	res.Outcome = "ok"
	return 0
}

func show(label string, v any) {
	b, _ := json.Marshal(v)
	fmt.Printf("%s: %s\n", label, b)
}
