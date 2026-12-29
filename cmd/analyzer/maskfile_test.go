package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const customerLine = "2026-10-27T05:05:12Z kernel: Out of memory: Kill process 77 (java) for customer CUST-424242 of Globex Corp score 900 or sacrifice child\n"

func maskEnv(t *testing.T) env {
	e := newEnv(t)
	if err := os.WriteFile(e.logFile, []byte(customerLine+oomLog), 0o600); err != nil {
		t.Fatal(err)
	}
	return e
}

func writeRules(t *testing.T, body string) string {
	p := filepath.Join(t.TempDir(), "mask.txt")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// askFakeModel runs the real program on the log with a key, against a local fake model service, and
// returns what the service received.
func askFakeModel(t *testing.T, e env, extra ...string) (string, result) {
	t.Helper()
	var mu sync.Mutex
	var got []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, b...)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"x","object":"chat.completion","model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"The JVM ran out of memory."}}]}`)
	}))
	defer srv.Close()
	keyFile := filepath.Join(e.work, "key.txt")
	os.WriteFile(keyFile, []byte("fake-key\n"), 0o600)
	args := append([]string{"--log-file", e.logFile, "--provider", "openai", "--model", "m",
		"--base-url", srv.URL + "/v1", "--api-key-file", keyFile}, extra...)
	r := run(t, e.work, e.home, e.noGit, args...)
	mu.Lock()
	defer mu.Unlock()
	return string(got), r
}

// What reaches the model service is what counts. Without rules the customer data is sent (so this test
// can fail); with --mask-file it is not, and the number of rules is printed but never the rules.
func TestMaskFileHidesCustomerDataFromTheModel(t *testing.T) {
	e := maskEnv(t)
	sent, r := askFakeModel(t, e)
	if r.code != 0 || !strings.Contains(sent, "CUST-424242") || !strings.Contains(sent, "Globex") {
		t.Fatalf("the test log must reach the model without rules (exit %d):\n%s\n%s", r.code, sent, r.stderr)
	}
	rules := writeRules(t, "text: Globex Corp\nregex: CUST-[0-9]{6}\n")
	sent, r = askFakeModel(t, e, "--mask-file", rules)
	all := sent + r.stdout + r.stderr
	if r.code != 0 || sent == "" {
		t.Fatalf("exit %d, request %q\n%s", r.code, sent, r.stderr)
	}
	for _, leak := range []string{"CUST-424242", "Globex"} {
		if strings.Contains(all, leak) {
			t.Fatalf("%q was not masked:\n%s", leak, all)
		}
	}
	if !strings.Contains(sent, "Out of memory") {
		t.Fatalf("the real error must stay readable:\n%s", sent)
	}
	if !strings.Contains(r.stderr, "2 extra masking rule(s) loaded") {
		t.Fatalf("the rule count is not shown:\n%s", r.stderr)
	}
}

// A rule file that cannot be used stops the run (never a silent run without the masking asked for), and
// the message does not repeat the rule.
func TestMaskFileProblemStopsTheRun(t *testing.T) {
	e := maskEnv(t)
	for name, body := range map[string]string{
		"empty match": "regex: (Globex-secret)*\n",
		"bad line":    "Globex-secret\n",
	} {
		r := e.logRun(t, e.noGit, "--mask-file", writeRules(t, body))
		all := r.stdout + r.stderr
		if r.code == 0 || !strings.Contains(all, "--mask-file") {
			t.Errorf("%s: want a refusal, got exit %d:\n%s", name, r.code, all)
		}
		if strings.Contains(all, "Globex-secret") || strings.Contains(all, "## Autonomous Log Analysis") {
			t.Errorf("%s: the message repeats the rule or a report was written:\n%s", name, all)
		}
	}
	if r := e.logRun(t, e.noGit, "--mask-file", filepath.Join(t.TempDir(), "missing.txt")); r.code == 0 {
		t.Error("a missing rule file was accepted")
	}
}

// With --server the work is done by the server, which has its own rules.
func TestMaskFileIsRefusedWithServerWithoutSymptom(t *testing.T) {
	e := newEnv(t)
	r := run(t, e.work, e.home, e.noGit, "--server", "127.0.0.1:1", "--mask-file", writeRules(t, "text: abcdef\n"))
	if r.code == 0 || !strings.Contains(r.stdout+r.stderr, "mask-file") {
		t.Fatalf("want a refusal naming --mask-file, got exit %d:\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestInvalidClientMaskStopsTransmission(t *testing.T) {
	e := newEnv(t)
	ts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("request sent despite invalid rule") }))
	defer ts.Close()
	r := run(t, e.work, e.home, e.noGit, "--server", ts.URL, "--symptom", "checkout", "--mask-file", writeRules(t, "regex: [\n"))
	if r.code == 0 || !strings.Contains(r.stderr, "--mask-file") {
		t.Error("expected explicit mask failure")
	}
}
