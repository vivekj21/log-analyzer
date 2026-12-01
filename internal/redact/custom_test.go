package redact

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func withRules(t *testing.T, file string) {
	t.Helper()
	r, err := ParseRules([]byte(file))
	if err != nil {
		t.Fatalf("rules refused: %v", err)
	}
	SetExtra(r)
	t.Cleanup(func() { SetExtra(nil) })
}

func TestTextRuleMasksAnyCase(t *testing.T) {
	withRules(t, "# our customer\ntext: Acme Payments Ltd\n")
	got := Redact("order from ACME payments ltd and Acme Payments Ltd failed")
	if strings.Contains(strings.ToLower(got), "acme") || strings.Count(got, "[REDACTED]") != 2 {
		t.Fatalf("not masked: %q", got)
	}
}

func TestTextRuleIsLiteralNotRegex(t *testing.T) {
	withRules(t, "text: a.b+c\n")
	if got := Redact("keep aXbbc but hide a.b+c"); got != "keep aXbbc but hide [REDACTED]" {
		t.Fatalf("got %q", got)
	}
}

func TestRegexRuleMasksCustomerIDs(t *testing.T) {
	withRules(t, `regex: \bCUST-[0-9]{6}\b`+"\n")
	got := Redact("charge CUST-123456 failed, CUST-12 is short")
	if got != "charge [REDACTED] failed, CUST-12 is short" {
		t.Fatalf("got %q", got)
	}
}

func TestBuiltInMaskingStillRunsAndCannotBeSwitchedOff(t *testing.T) {
	// A rule that tries to undo the placeholder, and one that matches the word password.
	withRules(t, "regex: REDACTED\ntext: password\n")
	got := Redact("password=" + canary + " mail bob@example.com")
	if strings.Contains(got, canary) || strings.Contains(got, "bob@example.com") {
		t.Fatalf("built-in masking was weakened: %q", got)
	}
}

func TestRulesCannotInsertText(t *testing.T) {
	// "$1" and "\1" are only text in a pattern; the replacement is always the fixed placeholder.
	withRules(t, `regex: (token)-[0-9]+`+"\n")
	if got := Redact("x token-77 y"); got != "x [REDACTED] y" {
		t.Fatalf("got %q", got)
	}
}

func TestRefusedRules(t *testing.T) {
	long := strings.Repeat("a", MaxPatternBytes+1)
	many := strings.Repeat("text: abcdef\n", MaxRules+1)
	cases := map[string]string{
		"empty match star":       "regex: a*\n",
		"empty match boundary":   `regex: \b` + "\n",
		"empty match line start": "regex: ^\n",
		"empty match line end":   "regex: (?m)$\n",
		"empty alternative":      "regex: (?:x|)\n",
		"not a rule":             "hello\n",
		"unknown kind":           "replace: abc\n",
		"empty rule":             "text:   \n",
		"short text":             "text: ab\n",
		"bad regex":              "regex: (abc\n",
		"too long":               "text: " + long + "\n",
		"too many":               many,
		"nul byte":               "text: abc\x00def\n",
		"not utf8":               "text: abc\xff\xfedef\n",
		"too big file":           strings.Repeat("# x\n", MaxRuleFileBytes),
	}
	for name, file := range cases {
		if _, err := ParseRules([]byte(file)); err == nil {
			t.Errorf("%s: the rule file was accepted", name)
		}
	}
}

func TestErrorsNeverRepeatTheRule(t *testing.T) {
	secret := "hunter2-customer-name"
	for _, file := range []string{
		"regex: (" + secret + "\n",
		"text: " + secret + strings.Repeat("x", MaxPatternBytes) + "\n",
		secret + "\n",
		"regex: " + secret + "*\n",
	} {
		_, err := ParseRules([]byte(file))
		if err == nil {
			continue
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error repeats the rule: %v", err)
		}
	}
}

func TestMuchLargerOutputFailsSafe(t *testing.T) {
	withRules(t, "regex: [a-z]\n") // one letter becomes ten characters
	in := strings.Repeat("a", 5000)
	if got := Redact(in); got != "[REDACTED]" {
		t.Fatalf("expected everything hidden, got %d bytes", len(got))
	}
}

func TestPathologicalPatternIsFast(t *testing.T) {
	withRules(t, "regex: (a+)+$\n")
	in := strings.Repeat("a", 200000) + "b"
	start := time.Now()
	Redact(in)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestLoadRulesFile(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "mask.txt")
	if err := os.WriteFile(good, []byte("text: Globex Corp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := LoadRulesFile(good)
	if err != nil || r.Len() != 1 {
		t.Fatalf("got %v, %v", r, err)
	}
	if _, err := LoadRulesFile(dir); err == nil {
		t.Error("a folder was accepted")
	}
	if _, err := LoadRulesFile(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing file was accepted")
	}
	big := filepath.Join(dir, "big.txt")
	if err := os.WriteFile(big, []byte(strings.Repeat("#", MaxRuleFileBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRulesFile(big); err == nil {
		t.Error("a too large file was accepted")
	}
	bad := filepath.Join(dir, "bad.txt")
	if err := os.WriteFile(bad, []byte("text: Globex Corp\nnonsense\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRulesFile(bad); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("want an error naming line 2, got %v", err)
	}
}

func TestNoRulesChangesNothing(t *testing.T) {
	SetExtra(nil)
	if got := Redact("plain text Acme"); got != "plain text Acme" {
		t.Fatalf("got %q", got)
	}
	var none *Rules
	if none.Len() != 0 || none.apply("x") != "x" {
		t.Fatal("nil rules must do nothing")
	}
}
