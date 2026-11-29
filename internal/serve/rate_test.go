package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"k8s-log-analyzer/internal/agent"
	"k8s-log-analyzer/internal/notify"
	"k8s-log-analyzer/internal/rating"
	"k8s-log-analyzer/internal/report"
)

// summaryFake answers every investigation with a report whose summary is chosen by the test.
type summaryFake struct{ summary string }

func (f summaryFake) Investigate(ctx context.Context, id string, req agent.Request) (agent.Result, error) {
	rep := report.Build("Root Cause: "+f.summary+"\nConfidence: HIGH\nEvidence:\n- `Reason: OOMKilled`\n\nROOT_CAUSE_CATEGORY: OOM_KILLED\n",
		report.Input{ID: id, Namespace: req.Namespace, Symptom: req.Symptom, Outputs: []report.Output{{Tool: "describe_pod", Text: "Reason: OOMKilled"}}})
	return agent.Result{ID: id, Status: agent.StatusDone, Markdown: rep.Markdown(), Report: &rep}, nil
}

type chatRig struct {
	ts    *httptest.Server
	s     *Server
	posts chan string
	file  string
}

// newChatRig starts a server whose chat address is a local receiver. Every post lands in posts.
func newChatRig(t *testing.T, inv Investigator, cfg Config, ratingsOn bool, status int) *chatRig {
	t.Helper()
	posts := make(chan string, 10)
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 1<<16)
		n, _ := r.Body.Read(b)
		posts <- string(b[:n])
		if status != 0 {
			w.WriteHeader(status)
		}
	}))
	t.Cleanup(recv.Close)
	snd, err := notify.New(recv.URL + "/hook")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Notifier = snd.ForceSlack()
	cfg.ModelName, cfg.Version, cfg.Mode = "rule-based", "v-test", "heuristic"
	rig := &chatRig{posts: posts, file: filepath.Join(t.TempDir(), "ratings.jsonl")}
	if ratingsOn {
		l, err := rating.Open(rig.file)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Ratings = l
	}
	cfg.LoopbackOnly = false
	s := New(cfg, inv)
	ctx, cancel := context.WithCancel(context.Background())
	go s.worker(ctx)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(func() { ts.Close(); cancel() })
	if ratingsOn {
		s.cfg.PublicURL = ts.URL
	}
	rig.ts, rig.s = ts, s
	return rig
}

func (r *chatRig) nextPost(t *testing.T) string {
	t.Helper()
	select {
	case p := <-r.posts:
		var o map[string]string
		if json.Unmarshal([]byte(p), &o) == nil && o["text"] != "" {
			return o["text"] // what Slack shows: the JSON is decoded
		}
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was posted to the chat address")
		return ""
	}
}

func (r *chatRig) noPost(t *testing.T, why string) {
	t.Helper()
	select {
	case p := <-r.posts:
		t.Fatalf("%s, but this was posted: %s", why, p)
	case <-time.After(300 * time.Millisecond):
	}
}

func (r *chatRig) lines(t *testing.T) []string {
	t.Helper()
	b, _ := os.ReadFile(r.file)
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

const oneAlert = `{"alerts":[{"status":"firing","labels":{"alertname":"CartDown","namespace":"shop","service":"cart"},"annotations":{"summary":"cart is down"}}]}`

var linkRe = regexp.MustCompile(`<(https?://[^|>]+)\|(Right|Partly|Wrong)>`)

func ratingLinks(t *testing.T, post string) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, m := range linkRe.FindAllStringSubmatch(post, -1) {
		got[m[2]] = m[1]
	}
	if len(got) != 3 {
		t.Fatalf("expected three rating links in: %s", post)
	}
	return got
}

func TestAlertIsPostedAndCanBeRatedFromTheLink(t *testing.T) {
	rig := newChatRig(t, summaryFake{"The pod was killed for memory."}, Config{Token: "tok"}, true, 0)
	if code, _, _ := do(t, "POST", rig.ts.URL+"/v1/alertmanager", oneAlert, map[string]string{"Authorization": "Bearer tok"}); code != 202 {
		t.Fatalf("alert not accepted: %d", code)
	}
	post := rig.nextPost(t)
	for _, want := range []string{"shop / cart", "OOM_KILLED", "confidence: high", "Was this right?"} {
		if !strings.Contains(post, want) {
			t.Fatalf("missing %q in %s", want, post)
		}
	}
	links := ratingLinks(t, post)

	// Opening the link (what a chat preview does) shows the page and records nothing. No token is needed.
	code, body, h := do(t, "GET", links["Wrong"], "", nil)
	if code != 200 || !strings.Contains(body, "Was this report right?") || !strings.Contains(body, "The pod was killed for memory.") {
		t.Fatalf("page: %d %s", code, body)
	}
	if !regexp.MustCompile(`value="wrong" required checked`).MatchString(body) {
		t.Fatalf("Wrong should be preselected by the link: %s", body)
	}
	for k, want := range map[string]string{"Cache-Control": "no-store", "Referrer-Policy": "no-referrer", "X-Frame-Options": "DENY"} {
		if h.Get(k) != want {
			t.Errorf("header %s = %q", k, h.Get(k))
		}
	}
	if !strings.Contains(h.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("CSP: %q", h.Get("Content-Security-Policy"))
	}
	if n := len(rig.lines(t)); n != 0 {
		t.Fatalf("opening the page must record nothing, got %d lines", n)
	}

	// Confirm records it.
	u, _ := url.Parse(links["Wrong"])
	form := url.Values{"k": {u.Query().Get("k")}, "r": {"wrong"}, "note": {"it was the\nconfig"}}.Encode()
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest("POST", u.Scheme+"://"+u.Host+u.Path, strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := noFollow.Do(req)
	if err != nil || resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("confirm: %v %v", resp, err)
	}
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "saved=wrong") {
		t.Fatalf("redirect: %s", loc)
	}
	ls := rig.lines(t)
	if len(ls) != 1 {
		t.Fatalf("want 1 rating line, got %v", ls)
	}
	for _, want := range []string{`"rating":"wrong"`, `"category":"OOM_KILLED"`, `"confidence":"high"`, `"evidence_check":"verified"`, `"model":"rule-based"`, `"version":"v-test"`, `"note":"it was the config"`} {
		if !strings.Contains(ls[0], want) {
			t.Errorf("missing %s in %s", want, ls[0])
		}
	}
	for _, leak := range []string{"Reason: OOMKilled", "namespace", "shop", "killed for memory"} {
		if strings.Contains(ls[0], leak) {
			t.Errorf("the ratings file must hold no cluster text: %q in %s", leak, ls[0])
		}
	}
	// The page after saving.
	_, body, _ = do(t, "GET", rig.ts.URL+resp.Header.Get("Location"), "", nil)
	if !strings.Contains(body, "Saved: you rated this report <b>Wrong</b>") {
		t.Fatalf("saved page: %s", body)
	}
}

func TestRatingPageRefusesWrongKeysAndRecordsNothing(t *testing.T) {
	rig := newChatRig(t, summaryFake{"x"}, Config{}, true, 0)
	do(t, "POST", rig.ts.URL+"/v1/alertmanager", oneAlert, nil)
	links := ratingLinks(t, rig.nextPost(t))
	u, _ := url.Parse(links["Right"])
	id := strings.TrimPrefix(u.Path, "/rate/")
	for name, target := range map[string]string{
		"no key":         rig.ts.URL + "/rate/" + id,
		"wrong key":      rig.ts.URL + "/rate/" + id + "?k=00000000000000000000000000000000",
		"unknown report": rig.ts.URL + "/rate/nosuchid?k=" + u.Query().Get("k"),
	} {
		if code, body, _ := do(t, "GET", target, "", nil); code != 404 || !strings.Contains(body, "does not work") {
			t.Errorf("%s: %d %s", name, code, body)
		}
		form := url.Values{"k": {"00000000000000000000000000000000"}, "r": {"right"}}.Encode()
		if code, _, _ := do(t, "POST", strings.Split(target, "?")[0], form, map[string]string{"Content-Type": "application/x-www-form-urlencoded"}); code != 404 {
			t.Errorf("%s: POST gave %d", name, code)
		}
	}
	if n := len(rig.lines(t)); n != 0 {
		t.Fatalf("nothing may be recorded, got %d", n)
	}
	// Right key, but no answer chosen: nothing is recorded, and the page says so.
	form := url.Values{"k": {u.Query().Get("k")}}.Encode()
	code, body, _ := do(t, "POST", rig.ts.URL+"/rate/"+id, form, map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if code != 200 || !strings.Contains(body, "Nothing was recorded") || len(rig.lines(t)) != 0 {
		t.Fatalf("%d %s", code, body)
	}
	// An invalid answer is refused too.
	form = url.Values{"k": {u.Query().Get("k")}, "r": {"great"}}.Encode()
	if _, body, _ := do(t, "POST", rig.ts.URL+"/rate/"+id, form, map[string]string{"Content-Type": "application/x-www-form-urlencoded"}); !strings.Contains(body, "Nothing was recorded") || len(rig.lines(t)) != 0 {
		t.Fatalf("%s", body)
	}
}

func TestRatingPageEscapesTheReportText(t *testing.T) {
	rig := newChatRig(t, summaryFake{`<script>alert(1)</script> & "quotes"`}, Config{}, true, 0)
	do(t, "POST", rig.ts.URL+"/v1/alertmanager", oneAlert, nil)
	post := rig.nextPost(t)
	if strings.Contains(post, "<script>") {
		t.Fatalf("Slack text must be escaped: %s", post)
	}
	links := ratingLinks(t, post)
	_, body, _ := do(t, "GET", links["Right"], "", nil)
	if strings.Contains(body, "<script>alert") || !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("page must escape the summary: %s", body)
	}
}

func TestRatingAPI(t *testing.T) {
	rig := newChatRig(t, summaryFake{"x"}, Config{Token: "tok"}, true, 0)
	auth := map[string]string{"Authorization": "Bearer tok"}
	_, body, _ := do(t, "POST", rig.ts.URL+"/v1/investigations?wait=true", `{"namespace":"shop"}`, auth)
	id := asMap(t, body)["id"].(string)
	rate := func(id, b string, hdr map[string]string) int {
		code, _, _ := do(t, "POST", rig.ts.URL+"/v1/investigations/"+id+"/rating", b, hdr)
		return code
	}
	if c := rate(id, `{"rating":"right"}`, nil); c != 401 {
		t.Fatalf("no token: %d", c)
	}
	if c := rate(id, `{"rating":"great"}`, auth); c != 400 {
		t.Fatalf("bad value: %d", c)
	}
	if c := rate(id, `{"rating":"right","extra":1}`, auth); c != 400 {
		t.Fatalf("unknown field: %d", c)
	}
	if c := rate(id, `nope`, auth); c != 400 {
		t.Fatalf("bad json: %d", c)
	}
	if c := rate("nosuchid", `{"rating":"right"}`, auth); c != 404 {
		t.Fatalf("unknown id: %d", c)
	}
	if n := len(rig.lines(t)); n != 0 {
		t.Fatalf("refused calls must record nothing, got %d", n)
	}
	if c := rate(id, `{"rating":"partly","note":"close"}`, auth); c != 200 {
		t.Fatalf("good rating: %d", c)
	}
	if c := rate(id, `{"rating":"right"}`, auth); c != 200 { // changed her mind
		t.Fatalf("second rating: %d", c)
	}
	entries, _, _ := rating.Read(rig.file)
	card := rating.Summarize(entries, 0)
	if len(entries) != 2 || card.Reports != 1 || card.All.Right != 1 || card.All.Partly != 0 {
		t.Fatalf("latest rating must win: %+v", card)
	}
}

func TestRatingAPIWithoutRatingsFile(t *testing.T) {
	rig := newChatRig(t, summaryFake{"x"}, Config{}, false, 0)
	_, body, _ := do(t, "POST", rig.ts.URL+"/v1/investigations?wait=true", `{"namespace":"shop"}`, nil)
	id := asMap(t, body)["id"].(string)
	code, body, _ := do(t, "POST", rig.ts.URL+"/v1/investigations/"+id+"/rating", `{"rating":"right"}`, nil)
	if code != 503 || !strings.Contains(body, "--ratings-file") {
		t.Fatalf("%d %s", code, body)
	}
}

func TestRatingOfAFailedInvestigationIsRefused(t *testing.T) {
	rig := newChatRig(t, &fake{status: agent.StatusFailed}, Config{}, true, 0)
	_, body, _ := do(t, "POST", rig.ts.URL+"/v1/investigations?wait=true", `{"namespace":"shop"}`, nil)
	id := asMap(t, body)["id"].(string)
	if code, _, _ := do(t, "POST", rig.ts.URL+"/v1/investigations/"+id+"/rating", `{"rating":"right"}`, nil); code != 409 {
		t.Fatalf("got %d", code)
	}
}

func TestRatingStillWorksAfterTheReportIsDropped(t *testing.T) {
	rig := newChatRig(t, summaryFake{"x"}, Config{ResultTTL: time.Hour}, true, 0)
	_, body, _ := do(t, "POST", rig.ts.URL+"/v1/investigations?wait=true", `{"namespace":"shop"}`, nil)
	id := asMap(t, body)["id"].(string)
	base := time.Now()
	rig.s.now = func() time.Time { return base.Add(3 * time.Hour) } // the report itself is gone after 1h
	if code, _, _ := do(t, "GET", rig.ts.URL+"/v1/investigations/"+id, "", nil); code != 404 {
		t.Fatalf("the report should be gone: %d", code)
	}
	if code, _, _ := do(t, "POST", rig.ts.URL+"/v1/investigations/"+id+"/rating", `{"rating":"right"}`, nil); code != 200 {
		t.Fatalf("a rating must still be possible: %d", code)
	}
	rig.s.now = func() time.Time { return base.Add(8 * 24 * time.Hour) }
	if code, _, _ := do(t, "POST", rig.ts.URL+"/v1/investigations/"+id+"/rating", `{"rating":"right"}`, nil); code != 404 {
		t.Fatalf("after 7 days the rating window is closed: %d", code)
	}
}

func TestManualInvestigationsOnlyPostWhenAsked(t *testing.T) {
	rig := newChatRig(t, summaryFake{"x"}, Config{}, true, 0)
	do(t, "POST", rig.ts.URL+"/v1/investigations?wait=true", `{"namespace":"shop"}`, nil)
	rig.noPost(t, "a plain request must not post")
	do(t, "POST", rig.ts.URL+"/v1/investigations?wait=true", `{"namespace":"shop","notify":true}`, nil)
	if p := rig.nextPost(t); !strings.Contains(p, "OOM_KILLED") {
		t.Fatalf("got %s", p)
	}
}

func TestNotifyTrueNeedsAChatAddress(t *testing.T) {
	ts, _ := start(t, Config{}, &fake{})
	code, body, _ := do(t, "POST", ts.URL+"/v1/investigations", `{"namespace":"shop","notify":true}`, nil)
	if code != 400 || !strings.Contains(body, "--notify-url-file") {
		t.Fatalf("%d %s", code, body)
	}
}

func TestBrokenChatAddressDoesNotHurtTheInvestigation(t *testing.T) {
	rig := newChatRig(t, summaryFake{"x"}, Config{}, true, 404)
	code, body, _ := do(t, "POST", rig.ts.URL+"/v1/investigations?wait=true", `{"namespace":"shop","notify":true}`, nil)
	if code != 200 || !strings.Contains(body, "OOM_KILLED") {
		t.Fatalf("the report must still be returned: %d %s", code, body)
	}
	rig.nextPost(t)
}

func TestFailedAlertInvestigationIsPostedWithoutRatingLinks(t *testing.T) {
	rig := newChatRig(t, &fake{status: agent.StatusFailed}, Config{}, true, 0)
	do(t, "POST", rig.ts.URL+"/v1/alertmanager", oneAlert, nil)
	p := rig.nextPost(t)
	if !strings.Contains(p, "could not finish") || strings.Contains(p, "Was this right") {
		t.Fatalf("got %s", p)
	}
}

func TestWithoutPublicAddressTheMessageShowsTheCommand(t *testing.T) {
	rig := newChatRig(t, summaryFake{"x"}, Config{}, true, 0)
	rig.s.cfg.PublicURL = ""
	do(t, "POST", rig.ts.URL+"/v1/alertmanager", oneAlert, nil)
	p := rig.nextPost(t)
	if !strings.Contains(p, "log-analyzer rate") || strings.Contains(p, "|Right>") {
		t.Fatalf("got %s", p)
	}
}

func TestWithoutRatingsTheMessageHasNoRatingHint(t *testing.T) {
	rig := newChatRig(t, summaryFake{"x"}, Config{}, false, 0)
	do(t, "POST", rig.ts.URL+"/v1/alertmanager", oneAlert, nil)
	if p := rig.nextPost(t); strings.Contains(p, "Was this right") {
		t.Fatalf("got %s", p)
	}
}
