// Command userinstall checks harness.InstallAgent the way a cloud computer
// uses it: run as an ordinary user with no root and no sudo, it installs an
// agent's default version, then checks that detection finds it from a
// service's bare PATH and that the binary runs. The nightly runs it in plain
// Ubuntu images.
//
//	userinstall --agent claude
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/inference-sh/agentprotocol/harness"
)

func main() {
	agent := flag.String("agent", "", "agent to install")
	version := flag.String("version", "", "version to install; empty for the default (tested) one")
	flag.Parse()
	if *agent == "" {
		fmt.Fprintln(os.Stderr, "usage: userinstall --agent <name> [--version x.y.z]")
		os.Exit(2)
	}
	if os.Geteuid() == 0 {
		fail("runs as root; the check is for an ordinary user")
	}

	if r := harness.AgentInstallable(context.Background(), *agent); r.Reason != "" {
		show("installable", r)
		fail("not installable here: %s %v", r.Reason, r.Missing)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	start := time.Now()
	r, err := harness.InstallAgent(ctx, *agent, harness.AgentInstallOptions{Version: *version, Log: os.Stderr})
	show("install", r)
	if err != nil {
		fail("install: %v", err)
	}
	fmt.Printf("installed %s %s in %s\n", *agent, r.Version, time.Since(start).Round(time.Second))

	// A service's PATH: the per-user bin directory is not on it.
	os.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	d := harness.DetectOne(*agent)
	show("detect", d)
	if d.Binary != r.Binary {
		fail("detect with a bare PATH found %q, installed %q", d.Binary, r.Binary)
	}
	if harness.ParseVersion(d.Version) != harness.ParseVersion(r.Version) {
		fail("detect read version %q, installed %q", d.Version, r.Version)
	}

	// Installing again (an upgrade to the same version) must leave a
	// working binary.
	r2, err := harness.InstallAgent(ctx, *agent, harness.AgentInstallOptions{Version: r.Version, Log: os.Stderr})
	if err != nil {
		show("reinstall", r2)
		fail("reinstall: %v", err)
	}
	fmt.Printf("ok: %s %s at %s\n", *agent, r.Version, r.Binary)
}

func show(label string, v any) {
	b, _ := json.Marshal(v)
	fmt.Printf("%s: %s\n", label, b)
}

func fail(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "FAIL: "+format+"\n", a...)
	os.Exit(1)
}
