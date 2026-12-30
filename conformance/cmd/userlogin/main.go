// Command userlogin runs harness.StartLogin for an agent, as the user who
// will run the agent.
//
//	userlogin --agent claude           sign in for real: prints the link (and
//	                                   code), reads a pasted code from stdin
//	userlogin --agent claude --probe   check every sign-in method (and provider
//	                                   choice) up to the prompt without signing
//	                                   in; prints the link's host and whether a
//	                                   code was found, never the link or code
//	--json out.json                    with --probe, also write the results
//
// A probe's outcome per method is ok, changed (the flow no longer looks the
// way the registry records it: no link, a link on another host, a code that
// should be there and is not, a wrong code no longer reported as
// code_rejected) or couldnt_check (the vendor could not be reached). Only
// changed exits 1.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"time"

	"github.com/inference-sh/agentprotocol/harness"
)

// Result is one probed sign-in method, as the nightly report reads it.
type Result struct {
	Agent     string `json:"agent"`
	Track     string `json:"track"`
	Version   string `json:"version,omitempty"`
	Method    string `json:"method"`
	Choice    string `json:"choice,omitempty"`
	Outcome   string `json:"outcome"` // ok | changed | couldnt_check
	Reason    string `json:"reason,omitempty"`
	Host      string `json:"host,omitempty"`
	CodeShown bool   `json:"code_shown"`
	NeedsCode bool   `json:"needs_code"`
	ExpiresIn string `json:"expires_in,omitempty"`
	At        string `json:"at"`
}

func main() {
	agent := flag.String("agent", "", "agent to sign in")
	probe := flag.Bool("probe", false, "check the flows without signing in")
	out := flag.String("json", "", "with --probe, write the results to this file")
	track := flag.String("track", "tested", "tested or newest, recorded in the results")
	flag.Parse()
	if *agent == "" {
		fmt.Fprintln(os.Stderr, "usage: userlogin --agent <name> [--probe [--json file]]")
		os.Exit(2)
	}
	if !*probe {
		signIn(*agent)
		return
	}

	version := harness.DetectOne(*agent).Version
	results := []Result{}
	changed := false
	for _, o := range harness.LoginOffers(*agent, version) {
		choices := []string{""}
		if len(o.Choices) > 0 {
			choices = choices[:0]
			for _, c := range o.Choices {
				choices = append(choices, c.ID)
			}
		}
		for _, choice := range choices {
			r := probeOne(*agent, o.Method, choice)
			r.Track, r.Version = *track, harness.ParseVersion(version)
			show("probe", r)
			results = append(results, r)
			changed = changed || r.Outcome == "changed"
		}
	}
	if len(results) == 0 {
		fmt.Println("no sign-in flows recorded for", *agent)
	}
	if *out != "" {
		b, _ := json.MarshalIndent(results, "", "  ")
		if err := os.WriteFile(*out, append(b, '\n'), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if changed {
		os.Exit(1)
	}
}

// probeOne starts one method, checks what it shows, and ends it: a paste
// flow is sent a wrong code and must answer code_rejected; any other flow
// is cancelled.
func probeOne(agent string, method harness.AuthKind, choice string) Result {
	r := Result{Agent: agent, Method: string(method), Choice: choice, At: time.Now().UTC().Format(time.RFC3339)}
	l, err := harness.StartLogin(context.Background(), agent, harness.LoginOptions{Method: method, Choice: choice})
	if err != nil {
		r.Outcome, r.Reason = "changed", "start_failed"
		return r
	}
	defer l.Cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	p, err := l.Prompt(ctx)
	if err != nil {
		l.Cancel()
		wctx, wcancel := context.WithTimeout(context.Background(), 30*time.Second)
		res := l.Wait(wctx)
		wcancel()
		switch {
		case res.Reason == harness.LoginNetwork:
			r.Outcome, r.Reason = "couldnt_check", string(res.Reason)
		case errors.Is(err, context.DeadlineExceeded):
			r.Outcome, r.Reason = "changed", "no_link_in_90s"
		default:
			r.Outcome, r.Reason = "changed", string(res.Reason)
		}
		return r
	}
	u, _ := url.Parse(p.URL)
	r.Host, r.CodeShown, r.NeedsCode = u.Hostname(), p.Code != "", p.NeedsCode
	if !p.ExpiresAt.IsZero() {
		r.ExpiresIn = time.Until(p.ExpiresAt).Round(time.Minute).String()
	}
	if harness.CheckLoginURL(agent, p.URL) != nil {
		r.Outcome, r.Reason = "changed", "link_not_allowed"
		return r
	}
	want := harness.LoginResult{State: harness.LoginCancelled}
	if p.NeedsCode {
		if err := l.Submit("not-a-real-code#not-a-real-state"); err != nil {
			r.Outcome, r.Reason = "changed", "submit_failed"
			return r
		}
		want = harness.LoginResult{State: harness.LoginFailed, Reason: harness.LoginCodeRejected}
	} else {
		l.Cancel()
	}
	wctx, wcancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer wcancel()
	got := l.Wait(wctx)
	switch {
	case got == want:
		r.Outcome = "ok"
	case got.Reason == harness.LoginNetwork:
		r.Outcome, r.Reason = "couldnt_check", string(got.Reason)
	case p.NeedsCode:
		// A wrong code must still read as code_rejected, or the card's
		// "that code wasn't accepted" goes quiet.
		r.Outcome, r.Reason = "changed", "wrong_code_gave_"+string(got.State)+"_"+string(got.Reason)
	default:
		r.Outcome, r.Reason = "changed", "cancel_gave_"+string(got.State)
	}
	return r
}

func signIn(agent string) {
	l, err := harness.StartLogin(context.Background(), agent, harness.LoginOptions{})
	if err != nil {
		fail("start: %v", err)
	}
	defer l.Cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	p, err := l.Prompt(ctx)
	if err != nil {
		l.Cancel()
		show("result", l.Wait(context.Background()))
		fail("prompt: %v", err)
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

func show(label string, v any) {
	b, _ := json.Marshal(v)
	fmt.Printf("%s: %s\n", label, b)
}

func fail(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "FAIL: "+format+"\n", a...)
	os.Exit(1)
}
