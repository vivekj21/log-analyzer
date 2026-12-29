package main

import (
	"errors"
	"strings"
	"unicode/utf8"
)

var categories = func() map[string]bool {
	m := map[string]bool{}
	for _, s := range strings.Fields("OOM_KILLED CRASHLOOP_BAD_CONFIG IMAGE_PULL_FAIL READINESS_PROBE_FAIL LIVENESS_PROBE_KILL DB_LOCK DEPENDENCY_DOWN DNS_FAIL QUOTA_EXCEEDED RBAC_DENIED UNSCHEDULABLE STORAGE_FAIL SERVICE_MISROUTE MISSING_CONFIG_OBJECT NO_FAULT CANNOT_DETERMINE") {
		m[s] = true
	}
	return m
}()

type report struct {
	section
	category, id, caseName string
}

func parseReport(data string) (report, error) {
	var p report
	invalid := errors.New("incomplete or incompatible incident report")
	if !utf8.ValidString(data) || strings.ContainsRune(data, 0) {
		return p, invalid
	}
	data = strings.ReplaceAll(data, "\r\n", "\n")
	data, _, _ = strings.Cut(data, "\n## 3. Log Excerpt Evidence\n")
	const title = "# Incident report: "
	if strings.Count(data, title) != 1 {
		return p, invalid
	}
	_, body, _ := strings.Cut(data, title)
	cat, body, _ := strings.Cut(body, "\n")
	if !categories[cat] || strings.Count(body, "ROOT_CAUSE_CATEGORY:") != 1 || !strings.HasSuffix(strings.TrimSpace(body), "\nROOT_CAUSE_CATEGORY: "+cat) {
		return p, invalid
	}
	body, footer, ok := strings.Cut(body, "\n---\nInvestigation ")
	if !ok {
		return p, invalid
	}
	p.id, footer, ok = strings.Cut(footer, " · namespace ")
	if !ok || p.id == "" {
		return p, invalid
	}
	ns, _, _ := strings.Cut(footer, " · ")
	p.caseName, ok = strings.CutPrefix(ns, "la-acc-")
	if !ok || p.caseName == "" {
		return p, invalid
	}
	var dest *[]string
	last := 0
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		n := 0
		switch line {
		case "## Why":
			n, dest = 1, &p.why
		case "## Evidence":
			n, dest = 2, &p.evidence
		case "## Ruled out":
			n, dest = 3, nil
		case "## What to do":
			n, dest = 4, &p.advice
		case "## Next command (suggested by the model; read it before you run it; this tool never runs it)":
			n, dest = 5, nil
		case "## Notes", "## Warnings":
			n, dest = 6, &p.notes
		default:
			if strings.HasPrefix(line, "#") {
				return p, invalid
			}
			if dest != nil {
				*dest = append(*dest, line)
			}
			continue
		}
		if n <= last {
			return p, invalid
		}
		last = n
	}
	if len(p.why) == 0 {
		return p, invalid
	}
	p.category = cat
	return p, nil
}
