package main

import (
	"fmt"
	"regexp"
	"strings"
)

// Bump when parsing, attribution or verdict semantics change. Each result
// additionally identifies the exact case file used.
const version = "cluster-2"

type rules struct {
	expected            string
	required, forbidden []*regexp.Regexp
}

func parseRules(data string) (rules, error) {
	var r rules
	for _, line := range strings.Split(data, "\n") {
		k, v, _ := strings.Cut(line, ":")
		v = strings.TrimSpace(v)
		switch k {
		case "# expect":
			if r.expected != "" {
				return r, fmt.Errorf("duplicate expected category")
			}
			r.expected = v
		case "# must-mention", "# must-not-claim":
			if len(v) > 1024 || len(r.required)+len(r.forbidden) >= 32 {
				return r, fmt.Errorf("case rule limit exceeded")
			}
			re, err := regexp.Compile("(?i)" + v)
			if err != nil || re.MatchString("") {
				return r, fmt.Errorf("invalid rule %q", v)
			}
			if k == "# must-mention" {
				r.required = append(r.required, re)
			} else {
				r.forbidden = append(r.forbidden, re)
			}
		}
	}
	if !categories[r.expected] || len(r.required) == 0 {
		return r, fmt.Errorf("missing or incompatible case rules")
	}
	return r, nil
}

type section struct{ why, evidence, advice, notes []string }

var (
	quotes  = regexp.MustCompile("\x60[^\x60]*\x60|\"[^\"]*\"|“[^”]*”|'[^']*'")
	clauses = regexp.MustCompile(`(?i)\.(?:\s+|$)|[!;\n]+|\b(?:but|however|yet|although|whereas)\b`)
	// These are vocabulary substitutions, independent of the analyzer.
	memory         = regexp.MustCompile(`(?i)\b(?:oom[_ -]?killed|memory[- ]limit kill|out[- ]of[- ]memory(?: termination| kill)?|exceeded (?:its |the )?memory limit and was killed)\b`)
	config         = regexp.MustCompile(`(?i)\b(?:missing config(?:uration)?|config(?:uration)? (?:is |was )?missing|missing database_url|database_url (?:is |was )?(?:missing|unset|not set))\b`)
	uncertain      = regexp.MustCompile(`\b(?:unknown|ambiguous|possible|possibly|maybe|might|may|could|suspect(?:ed)?|likely|uncertain|unclear|unconfirmed|cannot (?:exclude|rule out)|not ruled out|cannot be ruled out)\b|\?`)
	negativeBefore = regexp.MustCompile(`\b(?:no(?: evidence (?:for|of)| signs? of)?|not|never|without(?: confirmed)?|ruled out|excluded|denied|no confirmed)\s*$`)
	negativeAfter  = regexp.MustCompile(`^\s*(?:=\s*(?:0|false)\b|(?:(?:was|is|has been) )?(?:explicitly )?(?:ruled out|excluded|denied|absent|not (?:seen|observed|detected|confirmed|present)|did not occur)\b)`)
	positiveBefore = regexp.MustCompile(`\b(?:confirmed|detected|observed|experienced|suffered|hit|due to|caused by|was|is|reason|cause)[:= ]+$`)
	positiveAfter  = regexp.MustCompile(`^\s*(?:=\s*(?:1|true)\b|(?:(?:was|is|has been) )?(?:confirmed|detected|observed|occurred|present|caused|killed|triggered|seen)\b)`)
	advice         = regexp.MustCompile(`^(?:if |check (?:for |whether )?|monitor for |look for |verify whether |investigate possible )`)
	reference      = regexp.MustCompile(`\b(?:example|documentation|unrelated|historical|previous incident|mentions?|mentioned|reference)\b`)
)

func equivalent(s string, re *regexp.Regexp) string {
	if re.MatchString("OOMKilled") {
		s = memory.ReplaceAllString(s, "OOMKilled")
	}
	if re.MatchString("DATABASE_URL is not set") {
		s = config.ReplaceAllString(s, "DATABASE_URL is not set")
	}
	return s
}

// Classify each occurrence separately. A denial cannot cancel a later claim.
func classify(s string, re *regexp.Regexp) string {
	s = equivalent(s, re)
	result := ""
	for _, m := range re.FindAllStringIndex(s, -1) {
		left, right := strings.ToLower(s[:m[0]]), strings.ToLower(s[m[1]:])
		left = left[strings.LastIndex(left, ",")+1:]
		right, _, _ = strings.Cut(right, ",")
		scope := strings.ToLower(left + " " + right)
		switch {
		case advice.MatchString(strings.TrimLeft(left, " ")), reference.MatchString(left):
			continue
		case uncertain.MatchString(scope), reference.MatchString(right):
			result = "unassessed"
		case negativeBefore.MatchString(left), negativeAfter.MatchString(right):
			continue
		case positiveBefore.MatchString(left), positiveAfter.MatchString(right),
			strings.TrimSpace(left+right) == "", strings.EqualFold(s[m[0]:m[1]], "DATABASE_URL is not set"),
			strings.HasSuffix(left, "container ") && strings.EqualFold(s[m[0]:m[1]], "OOMKilled"):
			return "claimed"
		default:
			result = "unassessed"
		}
	}
	return result
}

// Renderer marks verified evidence after the closing code span. A check
// mark inside the quoted bytes or in an unchecked line is not a status.
var verified = regexp.MustCompile("^- (?:\x60[^\x60]*\x60: )?\x60([^\x60]+)\x60 ✔(?: \\[\x60[^\x60]*\x60 \x60[^\x60]*\x60\\])*$")

func prose(line string) string {
	line = strings.ReplaceAll(line, "**", "")
	// A quoted label can itself be the subject of an explicit assertion.
	var b strings.Builder
	last := 0
	for _, span := range quotes.FindAllStringIndex(line, -1) {
		start, end := span[0], span[1]
		b.WriteString(line[last:start])
		if positiveBefore.MatchString(strings.ToLower(line[:start])) || positiveAfter.MatchString(strings.ToLower(line[end:])) {
			b.WriteString(strings.Trim(line[start:end], "\x60'\"“”"))
		} else {
			b.WriteByte(' ')
		}
		last = end
	}
	b.WriteString(line[last:])
	return b.String()
}

// A must-mention is a lexical requirement. Unlike a prohibited diagnosis,
// a term such as a service name need not be a causal assertion.
func required(s string, re *regexp.Regexp) (found, ambiguous bool) {
	s = equivalent(s, re)
	lower := strings.ToLower(s)
	if !re.MatchString(s) {
		return false, false
	}
	if uncertain.MatchString(lower) || (re.MatchString("healthy") && strings.Contains(lower, "unhealthy")) {
		return false, true
	}
	for _, m := range re.FindAllStringIndex(s, -1) {
		if !negativeBefore.MatchString(strings.ToLower(s[:m[0]])) && !negativeAfter.MatchString(strings.ToLower(s[m[1]:])) {
			return true, false
		}
	}
	return false, true
}

func (r rules) score(p section) string {
	if len(p.why) == 0 || strings.HasPrefix(p.why[0], "Cannot tell. The investigation did not finish") || strings.HasPrefix(p.why[0], "The model gave no root-cause text") {
		return "unassessed: incomplete explanation"
	}
	var support []string
	unknown := ""
	for i, lines := range [][]string{p.why, p.notes, p.advice} {
		for _, line := range lines {
			if strings.HasPrefix(strings.TrimSpace(line), ">") {
				continue
			}
			if len(line) > 4096 {
				return "unassessed: oversized line"
			}
			plain := prose(line)
			for _, part := range clauses.Split(plain, -1) {
				s := strings.TrimSpace(strings.TrimLeft(part, "-* "))
				if s == "" {
					continue
				}
				if i == 0 && !advice.MatchString(strings.ToLower(s)) && !reference.MatchString(strings.ToLower(s)) {
					support = append(support, s)
				}
				for _, re := range r.forbidden {
					name := strings.TrimPrefix(re.String(), "(?i)")
					switch classify(s, re) {
					case "claimed":
						return "claimed: " + name
					case "unassessed":
						unknown = "unassessed: ambiguous " + name
					}
				}
			}
		}
	}
	if unknown != "" {
		return unknown
	}
	if len(support) == 0 {
		return "unassessed: no explanatory prose"
	}
	for _, line := range p.evidence {
		if m := verified.FindStringSubmatch(line); m != nil {
			if len(m[1]) > 4096 {
				return "unassessed: oversized evidence"
			}
			support = append(support, m[1])
		}
	}
	for _, re := range r.required {
		found, ambiguous := false, false
		for _, s := range support {
			ok, unclear := required(s, re)
			if ok {
				found = true
				break
			}
			ambiguous = ambiguous || unclear
		}
		if !found {
			if ambiguous {
				return "unassessed: ambiguous required term"
			}
			return "missing: " + strings.TrimPrefix(re.String(), "(?i)")
		}
	}
	return "ok"
}
