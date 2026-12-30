// Command userlogin runs harness.StartLogin for an agent, as the user who
// will run the agent.
//
//	userlogin --agent claude           sign in for real: prints the link (and
//	                                   code), reads a pasted code from stdin
//	userlogin --agent claude --probe   check the flow up to the prompt without
//	                                   signing in: the link's host and whether
//	                                   a code was found, never the link or code
//	                                   themselves; a paste flow is then sent a
//	                                   wrong code and must report code_rejected,
//	                                   a device flow is cancelled
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"time"

	"github.com/inference-sh/agentprotocol/harness"
)

func main() {
	agent := flag.String("agent", "", "agent to sign in")
	probe := flag.Bool("probe", false, "check the flow without signing in")
	flag.Parse()
	if *agent == "" {
		fmt.Fprintln(os.Stderr, "usage: userlogin --agent <name> [--probe]")
		os.Exit(2)
	}
	offers, _ := json.Marshal(harness.LoginOffers(*agent, ""))
	fmt.Printf("offers: %s\n", offers)

	l, err := harness.StartLogin(context.Background(), *agent, harness.LoginOptions{})
	if err != nil {
		fail("start: %v", err)
	}
	defer l.Cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	p, err := l.Prompt(ctx)
	if err != nil {
		l.Cancel()
		show("result", l.Wait(context.Background()))
		fail("prompt: %v", err)
	}

	if *probe {
		u, _ := url.Parse(p.URL)
		fmt.Printf("prompt: host=%s https=%v code_found=%v needs_code=%v expires_in=%s\n",
			u.Hostname(), u.Scheme == "https", p.Code != "", p.NeedsCode, until(p.ExpiresAt))
		if err := harness.CheckLoginURL(*agent, p.URL); err != nil {
			fail("link: %v", err)
		}
		want := harness.LoginResult{State: harness.LoginCancelled}
		if p.NeedsCode {
			if err := l.Submit("not-a-real-code#not-a-real-state"); err != nil {
				fail("submit: %v", err)
			}
			want = harness.LoginResult{State: harness.LoginFailed, Reason: harness.LoginCodeRejected}
		} else {
			l.Cancel()
		}
		wctx, wcancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer wcancel()
		r := l.Wait(wctx)
		show("result", r)
		if r != want {
			fail("want %+v", want)
		}
		fmt.Println("ok")
		return
	}

	fmt.Printf("\nOpen: %s\n", p.URL)
	if p.Code != "" {
		fmt.Printf("Enter this code there: %s\n", p.Code)
	}
	if p.NeedsCode {
		fmt.Print("Paste the code the page shows: ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if err := l.Submit(line); err != nil {
			fail("submit: %v", err)
		}
	}
	r := l.Wait(context.Background())
	show("result", r)
	if r.State != harness.LoginSucceeded {
		os.Exit(1)
	}
}

func until(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return time.Until(t).Round(time.Minute).String()
}

func show(label string, v any) {
	b, _ := json.Marshal(v)
	fmt.Printf("%s: %s\n", label, b)
}

func fail(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "FAIL: "+format+"\n", a...)
	os.Exit(1)
}
