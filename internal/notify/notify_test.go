package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func msg() Message {
	return Message{ID: "abc123", Status: "done", Namespace: "shop", Service: "cart", Category: "OOM_KILLED", Confidence: "HIGH",
		Summary: "The pod was killed for using too much memory.", CheckResult: "verified", Quoted: 2, Verified: 2,
		NextCommand: "kubectl describe pod cart-1 -n shop",
		Links:       &Links{Right: "https://la.example.com/rate/abc123?k=KEY&r=right", Partly: "https://la.example.com/rate/abc123?k=KEY&r=partly", Wrong: "https://la.example.com/rate/abc123?k=KEY&r=wrong"}}
}

func slackText2(t *testing.T, b []byte) string {
	t.Helper()
	var o map[string]string
	if err := json.Unmarshal(b, &o); err != nil {
		t.Fatal(err)
	}
	return o["text"]
}

func TestSlackMessageHasTheWholeStory(t *testing.T) {
	txt := slackText2(t, SlackBody(msg()))
	for _, want := range []string{"*shop / cart*", "`OOM_KILLED`", "confidence: high", "too much memory", "all 2 quoted lines found", "Try first: `kubectl describe pod cart-1 -n shop`", "<https://la.example.com/rate/abc123?k=KEY&r=right|Right>", "|Partly>", "|Wrong>", "id `abc123`"} {
		if !strings.Contains(txt, want) {
			t.Errorf("missing %q in:\n%s", want, txt)
		}
	}
}

func TestSlackTextFromTheClusterCannotInjectMarkup(t *testing.T) {
	m := msg()
	m.Summary = "<!channel> <@U123> see <http://evil.example|click> & more"
	m.NextCommand = "kubectl `rm` <x>"
	m.Namespace = "<!here>"
	txt := slackText2(t, SlackBody(m))
	for _, bad := range []string{"<!channel>", "<@U123>", "<http://evil", "<!here>", "<x>"} {
		if strings.Contains(txt, bad) {
			t.Errorf("%q must be escaped:\n%s", bad, txt)
		}
	}
	if !strings.Contains(txt, "&lt;!channel&gt;") || !strings.Contains(txt, "&amp; more") {
		t.Errorf("escaping missing:\n%s", txt)
	}
}

func TestSlackSummaryIsCappedAndOneLine(t *testing.T) {
	m := msg()
	m.Summary = strings.Repeat("word\n", 500)
	txt := slackText2(t, SlackBody(m))
	if len(txt) > 1800 {
		t.Fatalf("message too long: %d", len(txt))
	}
	if strings.Contains(strings.SplitN(txt, "\n", 3)[1], "word\nword") {
		t.Fatal("summary must be one line")
	}
}

func TestSlackRateCommandWhenNoLinks(t *testing.T) {
	m := msg()
	m.Links = nil
	m.RateCommand = true
	txt := slackText2(t, SlackBody(m))
	if !strings.Contains(txt, "log-analyzer rate abc123 right|partly|wrong") || strings.Contains(txt, "|Right>") {
		t.Fatalf("got:\n%s", txt)
	}
	m.RateCommand = false
	if txt := slackText2(t, SlackBody(m)); strings.Contains(txt, "Was this right") {
		t.Fatalf("no rating hint expected when ratings are off:\n%s", txt)
	}
}

func TestSlackFailureMessageHasNoRatingLinks(t *testing.T) {
	m := Message{ID: "x1", Status: "failed", Namespace: "shop", Error: "[TOOL_FAILED] kubectl said no", Links: &Links{Right: "https://a/b"}}
	txt := slackText2(t, SlackBody(m))
	if !strings.Contains(txt, "could not finish") || strings.Contains(txt, "Was this right") || strings.Contains(txt, "https://a/b") {
		t.Fatalf("got:\n%s", txt)
	}
}

func TestJSONBody(t *testing.T) {
	var o map[string]any
	if err := json.Unmarshal(JSONBody(msg()), &o); err != nil {
		t.Fatal(err)
	}
	if o["event"] != "investigation.finished" || o["category"] != "OOM_KILLED" || o["confidence"] != "high" || o["id"] != "abc123" {
		t.Fatalf("got %v", o)
	}
	if _, ok := o["rate_urls"].(map[string]any); !ok {
		t.Fatalf("rate_urls missing: %v", o)
	}
}

func TestNewChecksTheAddress(t *testing.T) {
	good := []string{"https://hooks.slack.com/services/T/B/X", "https://example.com/hook", "http://127.0.0.1:9/h", "http://localhost/h"}
	for _, g := range good {
		if _, err := New(g); err != nil {
			t.Errorf("%s should be accepted: %v", g, err)
		}
	}
	bad := []string{"", "hooks.slack.com/x", "http://example.com/h", "ftp://example.com/h", "https://", "http://10.0.0.5/h"}
	for _, b := range bad {
		_, err := New(b)
		if err == nil {
			t.Errorf("%q should be refused", b)
			continue
		}
		if b != "" && strings.Contains(err.Error(), "example.com") {
			t.Errorf("the error must not repeat the address: %v", err)
		}
	}
	s, _ := New("https://hooks.slack.com/services/T/B/X")
	if !s.IsSlack() || s.Host() != "hooks.slack.com" {
		t.Fatal("slack host not detected")
	}
	if o, _ := New("https://example.com/hook"); o.IsSlack() {
		t.Fatal("other hosts get the JSON format")
	}
}

func fast(s *Sender) *Sender { s.wait = func(int) time.Duration { return time.Millisecond }; return s }

func TestPostRetriesThenSucceeds(t *testing.T) {
	var n atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if string(b) != `{"a":1}` || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("bad request: %s %s", b, r.Header.Get("Content-Type"))
		}
		if n.Add(1) < 3 {
			w.WriteHeader(503)
		}
	}))
	defer ts.Close()
	s, _ := New(ts.URL + "/secret-path")
	if err := fast(s).Post(context.Background(), []byte(`{"a":1}`)); err != nil || n.Load() != 3 {
		t.Fatalf("err=%v calls=%d", err, n.Load())
	}
}

func TestPostGivesUpAtOnceOnAWrongAddress(t *testing.T) {
	var n atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { n.Add(1); w.WriteHeader(404) }))
	defer ts.Close()
	s, _ := New(ts.URL + "/secret-path")
	err := fast(s).Post(context.Background(), []byte("{}"))
	if err == nil || n.Load() != 1 || !strings.Contains(err.Error(), "check the notification address") {
		t.Fatalf("err=%v calls=%d", err, n.Load())
	}
	if strings.Contains(err.Error(), "secret-path") {
		t.Fatalf("the secret address leaked: %v", err)
	}
}

func TestPostRetriesOnTooManyRequestsAndNeverLeaksTheAddress(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(429) }))
	url := ts.URL + "/secret-path"
	s, _ := New(url)
	s.attempts = 3
	err := fast(s).Post(context.Background(), []byte("{}"))
	if err == nil || !strings.Contains(err.Error(), "gave up after 3 tries") || strings.Contains(err.Error(), "secret-path") {
		t.Fatalf("err=%v", err)
	}
	ts.Close()
	err = fast(s).Post(context.Background(), []byte("{}")) // now nothing is listening
	if err == nil || strings.Contains(err.Error(), "secret-path") || strings.Contains(err.Error(), "127.0.0.1:") {
		t.Fatalf("connection errors must not repeat the address: %v", err)
	}
}

func TestPostDoesNotFollowRedirects(t *testing.T) {
	var other atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { other.Add(1) }))
	defer target.Close()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 302) }))
	defer ts.Close()
	s, _ := New(ts.URL)
	if err := fast(s).Post(context.Background(), []byte("{}")); err == nil || other.Load() != 0 {
		t.Fatalf("a redirect must not be followed: err=%v hits=%d", err, other.Load())
	}
}

func TestPostStopsWhenTheContextEnds(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer ts.Close()
	s, _ := New(ts.URL)
	s.wait = func(int) time.Duration { return time.Hour }
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := s.Post(ctx, []byte("{}")); err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("err=%v after %s", err, time.Since(start))
	}
}

func TestNotifySeparatesSupportFromQuotes(t *testing.T) {
	m := msg()
	m.Category = "CANNOT_DETERMINE"
	m.DiagnosticSupport = "unsupported"
	text := slackText2(t, SlackBody(m))
	if !strings.Contains(text, "all 2 quoted lines found") || !strings.Contains(text, "Diagnostic support: unsupported") {
		t.Fatal(text)
	}
	var body map[string]any
	if err := json.Unmarshal(JSONBody(m), &body); err != nil || body["diagnostic_support"] != "unsupported" || body["evidence_check"] != "verified" {
		t.Fatalf("%v %v", err, body)
	}
}

func TestWebhookPlaintextHosts(t *testing.T) {
	if _, err := New("http://service.localhost/hook"); err == nil {
		t.Error("accepted nonliteral loopback alias")
	}
	if _, err := New("http://LOCALHOST/hook"); err == nil {
		t.Error("accepted a name outside the HTTP proxy bypass")
	}
}

func TestWebhookRejectsDowngrade(t *testing.T) {
	var sent, forwarded atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { forwarded.Add(1) }))
	defer target.Close()
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent.Add(1)
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	s, err := New(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	s.client.Transport = origin.Client().Transport
	err = fast(s).Post(t.Context(), []byte(`{"log":"synthetic"}`))
	if err == nil || sent.Load() != 1 || forwarded.Load() != 0 {
		t.Fatalf("sent %d, forwarded %d, error %v", sent.Load(), forwarded.Load(), err)
	}
}
