// Package notify posts a finished investigation to a chat tool (ChatOps), so people see the answer
// where they already are, without asking for it.
//
// A Slack incoming-webhook address gets a short Slack message. Any other address gets a small JSON
// body that a ticket tool or a script can read. The address is a secret (anyone who has it can post
// into the channel), so it is never printed and never put in an error message.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Links are the three rating links of one report.
type Links struct{ Right, Partly, Wrong string }

// Message is what is said about one finished investigation.
type Message struct {
	ID, Status, Namespace, Service string
	Category, Confidence, Summary  string
	NextCommand, FirstStep         string
	CheckResult                    string // verified, partial, failed, unquoted, not_needed
	DiagnosticSupport              string
	Quoted, Verified               int
	Error                          string // set when the investigation failed or timed out
	Links                          *Links // set when people can rate by link
	RateCommand                    bool   // no links: tell people the terminal command
}

// Sender posts messages to one address.
type Sender struct {
	url      *url.URL
	slack    bool
	client   *http.Client
	attempts int
	wait     func(attempt int) time.Duration
}

// New checks the address and returns a Sender. The address must be https. Plain http is allowed
// only for this computer (for testing), because the address itself is a secret.
func New(raw string) (*Sender, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("the notification address is not a web address (the address itself is not shown, because it is a secret)")
	}
	host := u.Hostname()
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && isLoopback(host):
	default:
		return nil, fmt.Errorf("the notification address must start with https:// (plain http is allowed only for localhost)")
	}
	return &Sender{
		url:      u,
		slack:    host == "hooks.slack.com" || host == "hooks.slack-gov.com",
		client:   &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		attempts: 4,
		wait:     func(a int) time.Duration { return time.Duration(a*a) * 2 * time.Second },
	}, nil
}

func isLoopback(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ForceSlack makes the Sender write Slack-format messages whatever the address is. Slack-compatible
// servers and tests use it.
func (s *Sender) ForceSlack() *Sender { s.slack = true; return s }

// Host is the only part of the address that is safe to show.
func (s *Sender) Host() string { return s.url.Hostname() }

// IsSlack says whether messages are written in Slack's format.
func (s *Sender) IsSlack() bool { return s.slack }

// Body writes the message in the format this address wants.
func (s *Sender) Body(m Message) []byte {
	if s.slack {
		return SlackBody(m)
	}
	return JSONBody(m)
}

// Post sends the body. It retries on a busy or failing receiver, and gives up at once on an error
// that retrying cannot fix (a wrong address, a removed webhook).
func (s *Sender) Post(ctx context.Context, body []byte) error {
	var last error
	for a := 1; a <= s.attempts; a++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url.String(), bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("cannot build the request")
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := s.client.Do(req)
		if err == nil {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			switch {
			case resp.StatusCode >= 200 && resp.StatusCode < 300:
				return nil
			case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
				last = fmt.Errorf("%s answered %d", s.Host(), resp.StatusCode)
			default:
				return fmt.Errorf("%s answered %d: check the notification address (it may have been removed)", s.Host(), resp.StatusCode)
			}
		} else {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			last = fmt.Errorf("cannot reach %s", s.Host()) // the real error text would contain the secret address
		}
		if a == s.attempts {
			break
		}
		select {
		case <-time.After(s.wait(a)):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return fmt.Errorf("%v (gave up after %d tries)", last, s.attempts)
}

// ---- Slack ----

// slackText makes text from the cluster safe in Slack's message format: &, < and > are the only
// characters Slack treats as markup, and escaping them also disables @channel and other mentions.
func slackText(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if rs := []rune(s); len(rs) > max {
		s = string(rs[:max-1]) + "…"
	}
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func checkWords(m Message) string {
	switch m.CheckResult {
	case "verified":
		return fmt.Sprintf("all %d quoted lines found in the tool output", m.Quoted)
	case "partial", "failed":
		return fmt.Sprintf("only %d of %d quoted lines found in the tool output", m.Verified, m.Quoted)
	case "unquoted":
		return "not checked (no lines were quoted)"
	}
	return ""
}

// SlackBody is the Slack message. It is short on purpose: the answer, how far to trust it, the
// first thing to try, and how to rate it.
func SlackBody(m Message) []byte {
	where := slackText(m.Namespace, 63)
	if m.Service != "" {
		where += " / " + slackText(m.Service, 63)
	}
	var b strings.Builder
	if m.Error != "" {
		fmt.Fprintf(&b, "*%s*: the investigation could not finish (%s).\n%s\n", where, slackText(m.Status, 20), slackText(m.Error, 300))
		fmt.Fprintf(&b, "id `%s`", slackText(m.ID, 40))
		return mustJSON(map[string]string{"text": b.String()})
	}
	conf := ""
	if m.Confidence != "" {
		conf = " (confidence: " + slackText(strings.ToLower(m.Confidence), 20) + ")"
	}
	fmt.Fprintf(&b, "*%s*: `%s`%s\n", where, slackText(m.Category, 60), conf)
	if m.Summary != "" {
		fmt.Fprintf(&b, "%s\n", slackText(m.Summary, 400))
	}
	if w := checkWords(m); w != "" {
		fmt.Fprintf(&b, "Evidence check: %s\n", w)
	}
	if m.DiagnosticSupport != "" {
		fmt.Fprintf(&b, "Diagnostic support: %s\n", slackText(m.DiagnosticSupport, 30))
	}
	switch {
	case m.NextCommand != "":
		fmt.Fprintf(&b, "Try first: `%s`\n", strings.ReplaceAll(slackText(m.NextCommand, 200), "`", "'"))
	case m.FirstStep != "":
		fmt.Fprintf(&b, "Try first: %s\n", slackText(m.FirstStep, 200))
	}
	switch {
	case m.Links != nil:
		fmt.Fprintf(&b, "\nWas this right?  <%s|Right> · <%s|Partly> · <%s|Wrong>\n", m.Links.Right, m.Links.Partly, m.Links.Wrong)
	case m.RateCommand:
		b.WriteString("\nWas this right? From a terminal: `log-analyzer rate " + slackText(m.ID, 40) + " right|partly|wrong` (with your usual --server and --token-file)\n")
	}
	fmt.Fprintf(&b, "id `%s`", slackText(m.ID, 40))
	return mustJSON(map[string]string{"text": b.String()})
}

// ---- plain JSON ----

// JSONBody is the body for any address that is not Slack: small, stable, and easy to read from a script.
func JSONBody(m Message) []byte {
	out := map[string]any{
		"event": "investigation.finished", "id": m.ID, "status": m.Status,
		"namespace": m.Namespace, "service": m.Service,
	}
	if m.Error != "" {
		out["error"] = m.Error
		return mustJSON(out)
	}
	out["category"] = m.Category
	out["confidence"] = strings.ToLower(m.Confidence)
	out["summary"] = m.Summary
	out["evidence_check"] = m.CheckResult
	if m.DiagnosticSupport != "" {
		out["diagnostic_support"] = m.DiagnosticSupport
	}
	if m.NextCommand != "" {
		out["next_command"] = m.NextCommand
	}
	if m.FirstStep != "" {
		out["first_step"] = m.FirstStep
	}
	if m.Links != nil {
		out["rate_urls"] = map[string]string{"right": m.Links.Right, "partly": m.Links.Partly, "wrong": m.Links.Wrong}
	}
	return mustJSON(out)
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte(`{"text":"investigation finished"}`)
	}
	return b
}
