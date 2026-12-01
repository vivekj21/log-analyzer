package redact

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"regexp/syntax"
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

// Extra masking rules, written by the person who runs the program (a file given with --mask-file).
//
// What a rule can do is deliberately small, so a rule file cannot be used to hurt the program or to
// weaken masking:
//   - Rules only ADD masking. The built-in patterns always run first and cannot be switched off.
//   - A rule can only replace what it matches with [REDACTED]. There is no replacement text, so a rule
//     cannot insert text or copy a matched part somewhere else.
//   - Go regular expressions (RE2) never backtrack, so no pattern can make the program run for ever.
//   - The file, the number of rules and the size of a rule are limited.
//   - A rule that matches nothing (empty matches) is refused, and a rule that makes the text much
//     bigger makes the whole text [REDACTED] (it fails safe, towards hiding more).
//   - Error messages name the line and the problem, never the content of the line: a rule can be a
//     secret itself (for example a customer name).
const (
	// MaxRuleFileBytes is the largest rule file that is read.
	MaxRuleFileBytes = 64 * 1024
	// MaxRules is the most rules in one file.
	MaxRules = 50
	// MaxPatternBytes is the longest text or pattern on one line.
	MaxPatternBytes = 200
	// MinTextRunes is the shortest text rule. A one or two letter word would mask half of every log.
	MinTextRunes = 3
)

// Rules is a checked, ready-to-use list of extra masking rules. A nil *Rules does nothing.
type Rules struct {
	res []*regexp.Regexp
}

// Len is the number of rules.
func (r *Rules) Len() int {
	if r == nil {
		return 0
	}
	return len(r.res)
}

// probes are texts used to find rules that match the empty string anywhere (for example "a*", "\b", "^").
var probes = []string{"", "a", " ", "ab cd", "a\nb\n", "x_1.2-3@y", "\t"}

// ParseRules checks and compiles a rule file. Each line is empty, a comment (starting with #),
// "text: some words" (found anywhere, upper or lower case) or "regex: a Go regular expression".
func ParseRules(data []byte) (*Rules, error) {
	if len(data) > MaxRuleFileBytes {
		return nil, fmt.Errorf("the rule file is larger than %d bytes", MaxRuleFileBytes)
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return nil, fmt.Errorf("the rule file is not plain UTF-8 text")
	}
	r := &Rules{}
	for i, line := range strings.Split(string(data), "\n") {
		n := i + 1
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		kind, value, ok := strings.Cut(line, ":")
		kind, value = strings.ToLower(strings.TrimSpace(kind)), strings.TrimSpace(value)
		if !ok || (kind != "text" && kind != "regex") {
			return nil, fmt.Errorf("line %d: a rule starts with \"text:\" or \"regex:\" (empty lines and lines starting with # are skipped)", n)
		}
		if len(r.res) >= MaxRules {
			return nil, fmt.Errorf("line %d: more than %d rules", n, MaxRules)
		}
		if value == "" {
			return nil, fmt.Errorf("line %d: the rule is empty", n)
		}
		if len(value) > MaxPatternBytes {
			return nil, fmt.Errorf("line %d: the rule is longer than %d bytes", n, MaxPatternBytes)
		}
		var pattern string
		if kind == "text" {
			if utf8.RuneCountInString(value) < MinTextRunes {
				return nil, fmt.Errorf("line %d: a text rule needs at least %d characters", n, MinTextRunes)
			}
			pattern = "(?i)" + regexp.QuoteMeta(value)
		} else {
			// The Go parser's message can repeat part of the pattern, so only its short code is shown.
			if _, err := syntax.Parse(value, syntax.Perl); err != nil {
				if se, ok := err.(*syntax.Error); ok {
					return nil, fmt.Errorf("line %d: not a valid regular expression (%s)", n, se.Code)
				}
				return nil, fmt.Errorf("line %d: not a valid regular expression", n)
			}
			pattern = value
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("line %d: the regular expression is too complex", n)
		}
		for _, p := range probes {
			for _, m := range re.FindAllStringIndex(p, -1) {
				if m[0] == m[1] {
					return nil, fmt.Errorf("line %d: the rule can match nothing at all (an empty match), for example \"a*\" or \"\\b\". Make it match at least one character", n)
				}
			}
		}
		r.res = append(r.res, re)
	}
	return r, nil
}

// LoadRulesFile reads and checks a rule file. The file must be a normal file.
func LoadRulesFile(path string) (*Rules, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read the rule file: %v", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a normal file", path)
	}
	if fi.Size() > MaxRuleFileBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, MaxRuleFileBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read the rule file: %v", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxRuleFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read the rule file: %v", err)
	}
	r, err := ParseRules(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return r, nil
}

var extra atomic.Pointer[Rules]

// SetExtra sets the extra rules used by every later call of Redact. Call it once, at start-up.
// nil switches them off.
func SetExtra(r *Rules) { extra.Store(r) }

// apply masks every match of every rule. It never inserts anything but the fixed placeholder, skips
// empty matches, and if the result became much larger than the input it returns only the
// placeholder (more hiding, never less).
func (r *Rules) apply(s string) string {
	if r.Len() == 0 || s == "" {
		return s
	}
	out := s
	for _, re := range r.res {
		idx := re.FindAllStringIndex(out, -1)
		if len(idx) == 0 {
			continue
		}
		var b strings.Builder
		last := 0
		for _, m := range idx {
			if m[1] == m[0] {
				continue
			}
			b.WriteString(out[last:m[0]])
			b.WriteString(placeholder)
			last = m[1]
		}
		b.WriteString(out[last:])
		out = b.String()
		if len(out) > 2*len(s)+1024 {
			return placeholder
		}
	}
	return out
}
