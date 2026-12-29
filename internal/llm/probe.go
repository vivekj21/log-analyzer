package llm

import (
	"regexp"
	"strings"
)

var (
	hintWord       = regexp.MustCompile(`[a-z0-9]+(?:[-.][a-z0-9]+)*`)
	podObject      = regexp.MustCompile(`(?i)\bpod/([-a-z0-9.]+)\b`)
	probeFailure   = regexp.MustCompile(`(?i)^(readiness|liveness|startup) probe failed(?:$|:)`)
	eventHeader    = regexp.MustCompile(`(?i)^(?:\S+ )?(warning unhealthy|normal killing) $`)
	negativeProbe  = regexp.MustCompile(`(?i)failed: *(?:false|0|none|never|not observed)\b`)
	probeKill      = regexp.MustCompile(`(?i)^container \S+ failed liveness probe, will be restarted[.]?$`)
	recoveredProbe = regexp.MustCompile(`(?i)\b(recovered|probe succeeded|probe passed|now ready)\b`)
)

// ProbeDiagnosis returns a category and the decisive event. The pod table
// describes current readiness. A restart count alone cannot explain a kill.
func ProbeDiagnosis(pods, events, symptom string) (string, string) {
	if !strings.Contains(strings.ToLower(events), "pod/") {
		return "", ""
	}
	rows := podRowRegex.FindAllStringSubmatch(pods, -1)
	// Prefer an explicitly named pod over a workload prefix. A tie
	// leaves no unique target and cannot support a specific verdict.
	var pod string
	var unready, ambiguous bool
	hint := " " + strings.Join(hintWord.FindAllString(strings.ToLower(symptom), -1), " ") + " "
	words := strings.Fields(hint)
	best := 0
	for _, row := range rows {
		name := row[1]
		rank := 1
		if strings.Contains(hint, " "+name+" ") {
			rank = 3
		} else {
			for _, word := range words {
				if strings.HasPrefix(name, word+"-") {
					rank = 2
					break
				}
			}
		}
		if rank > best {
			pod = name
			best = rank
			ambiguous = false
			unready = row[2] != row[3] && row[4] == "Running"
		} else if rank == best {
			ambiguous = true
		}
	}
	if target := podObject.FindStringSubmatch(symptom); target != nil && target[1] != pod {
		return "", ""
	}
	var first, ready, kill string
	var recovered, otherFailure bool
	for line := range strings.SplitSeq(events, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		obj := podObject.FindStringSubmatchIndex(line)
		if obj == nil || pod == "" || line[obj[2]:obj[3]] != pod {
			continue
		}
		msg := strings.TrimSpace(line[obj[1]:])
		if recoveredProbe.MatchString(msg) {
			recovered = true
			continue
		}
		lower := strings.ToLower(line)
		if !strings.Contains(lower, "probe failed") && !strings.Contains(lower, "unhealthy") && !strings.Contains(lower, "failed liveness probe") {
			continue
		}
		if first == "" {
			first = line
		}
		header := eventHeader.FindStringSubmatch(line[:obj[0]])
		if header == nil || negativeProbe.MatchString(msg) {
			continue
		}
		if strings.EqualFold(header[1], "Normal Killing") {
			if probeKill.MatchString(msg) {
				kill = line
			}
			continue
		}
		if m := probeFailure.FindStringSubmatch(msg); m != nil {
			if strings.EqualFold(m[1], "readiness") {
				ready = line
			} else {
				otherFailure = true
				first = line
			}
		}
	}
	if !ambiguous && !recovered {
		if kill != "" {
			return CategoryLivenessProbeKill, kill
		}
		if ready != "" && !otherFailure && unready {
			return CategoryReadinessProbeFail, ready
		}
	}
	if first != "" {
		return CategoryCannotDetermine, first
	}
	return "", ""
}

func probeFromPrompt(text string) (string, string) {
	hint, data, wrapped := strings.Cut(text, "## Initial Telemetry & Discovery Data")
	if !wrapped {
		// Standalone text has no verified event source. Only an explicit
		// readiness statement can support a tentative classification.
		if !strings.Contains(text, "\n") && !podRowRegex.MatchString(text) {
			msg := text
			if strings.HasPrefix(text, "pod in ") {
				_, msg, _ = strings.Cut(text, ": ")
			}
			if m := probeFailure.FindStringSubmatch(msg); m != nil && strings.EqualFold(m[1], "readiness") && !negativeProbe.MatchString(msg) {
				return CategoryReadinessProbeFail, text
			}
			if strings.Contains(strings.ToLower(text), "probe failed") || strings.Contains(strings.ToLower(text), "unhealthy") {
				return CategoryCannotDetermine, text
			}
		}

		hint, _, _ := strings.Cut(text, "\n")
		if podRowLine.MatchString(hint) {
			hint = ""
		}
		return ProbeDiagnosis(text, text, hint)
	}
	_, events, ok := strings.Cut(data, "Tool: get_events\n")
	if !ok {
		return "", ""
	}
	events, _, _ = strings.Cut(events, "\n### [")
	_, hint, _ = strings.Cut(hint, "source=reported_symptom>>>\n")
	hint, _, _ = strings.Cut(hint, "\n")
	return ProbeDiagnosis(data, events, hint)
}
