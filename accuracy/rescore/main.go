// Command rescore reads local cluster reports only.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type result struct {
	Source, ReportSHA256, Case, RulesSHA256                                                   string
	Investigation, Model, Run, Revision, OriginalVersion                                      string
	OriginalRulesSHA256, Reason                                                               string
	OriginalCategory, OriginalExplanation, Diagnosis, Expected, Category, Explanation, Change string
}

func read(path string) (string, error) {
	const limit = 2 << 20
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return "", fmt.Errorf("invalid file %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if len(b) > limit {
		return "", fmt.Errorf("oversize file")
	}
	return string(b), err
}

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func (r *result) evaluate(path, dir string) {
	r.Category = "unassessed"
	data, err := read(path)
	if err != nil {
		r.Explanation = "invalid: missing or unreadable report"
		return
	}
	r.ReportSHA256 = digest(data)
	p, err := parseReport(data)
	if err != nil {
		r.Explanation = "invalid: " + err.Error()
		return
	}
	r.Diagnosis, r.Investigation = p.category, p.id
	if r.Case == "" {
		r.Case = p.caseName
	}
	if !filepath.IsLocal(r.Case) || filepath.Base(r.Case) != r.Case || r.Case == "." || p.caseName != r.Case {
		r.Explanation = "invalid: missing or inconsistent case"
		return
	}
	data, err = read(filepath.Join(dir, r.Case+".yaml"))
	if err != nil {
		r.Explanation = "unassessed: no case rules"
		return
	}
	r.RulesSHA256 = digest(data)
	rules, err := parseRules(data)
	if err != nil {
		r.Explanation = "unassessed: invalid rules"
		return
	}
	r.Expected = rules.expected
	r.Category = "incorrect"
	if r.Diagnosis == r.Expected {
		r.Category = "correct"
	}
	r.Explanation = rules.score(p.section)
}

func (r result) change() string {
	switch {
	case strings.HasPrefix(r.Explanation, "invalid:"):
		return "missing or invalid"
	case strings.HasPrefix(r.Explanation, "unassessed:"):
		return "unassessed"
	case r.OriginalExplanation == "ok":
		if r.Explanation == "ok" {
			return "unchanged pass"
		}
		return "pass to fail"
	case strings.HasPrefix(r.OriginalExplanation, "missing: "), strings.HasPrefix(r.OriginalExplanation, "claimed: "):
		if r.Explanation == "ok" {
			return "fail to pass"
		}
		return "unchanged failure"
	default:
		return "no baseline"
	}
}

func batch(input, out, dir, name string) error {
	if input == "" || out == "" {
		return fmt.Errorf("supply -input and -out")
	}
	entries, err := os.ReadDir(input)
	if err != nil {
		return err
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if strings.HasSuffix(e.Name(), ".md") {
			files = append(files, e.Name())
			continue
		}
		if !strings.Contains(e.Name(), ".") {
			if _, err := os.Lstat(filepath.Join(input, e.Name()+".md")); os.IsNotExist(err) {
				files = append(files, e.Name()+".md")
			}
		}
	}
	if len(files) == 0 {
		return fmt.Errorf("no reports or cells")
	}
	sort.Strings(files)
	counts := map[string]int{"unchanged pass": 0, "unchanged failure": 0, "fail to pass": 0, "pass to fail": 0, "unassessed": 0, "missing or invalid": 0, "no baseline": 0}
	var rows []result
	var md strings.Builder
	fmt.Fprintf(&md, "# Cluster rescoring (%s)\n\n%d inputs. Explanation transitions compare assessed pairs only. Category equality is separate.\n\n", version, len(files))
	for _, file := range files {
		r := result{Source: file, Case: name}
		path := filepath.Join(input, file)
		if pos := strings.LastIndex(file, "-"); pos >= 0 {
			suffix := strings.TrimSuffix(file[pos+1:], ".md")
			if n, err := strconv.Atoi(suffix); err == nil && n > 0 {
				r.Run = suffix
			}
		}
		if old, err := read(strings.TrimSuffix(path, ".md")); err == nil {
			lines := strings.Split(strings.TrimSpace(old), "\n")
			if len(lines) >= 2 && categories[lines[0]] {
				r.OriginalCategory, r.OriginalExplanation = lines[0], lines[1]
				if len(lines) >= 8 {
					r.OriginalRulesSHA256 = lines[7]
				}
				if len(lines) >= 7 {
					if name == "" {
						r.Case = lines[2]
					}
					r.Model, r.Run, r.Revision, r.OriginalVersion = lines[3], lines[4], lines[5], lines[6]
				}
			}
		}
		r.evaluate(path, dir)
		r.Change = r.change()
		r.Reason = r.Explanation
		if r.Change == "fail to pass" {
			r.Reason = "Required terms found in eligible sections and no affirmative prohibited claims detected under " + version
		}
		counts[r.Change]++
		rows = append(rows, r)
		fmt.Fprintf(&md, "    %q case=%q model=%q run=%q revision=%q investigation=%q\n", file, r.Case, r.Model, r.Run, r.Revision, r.Investigation)
		fmt.Fprintf(&md, "    old %q %q -> %q expected %q (%s), %s (%q)\n\n", r.OriginalCategory, r.OriginalExplanation, r.Diagnosis, r.Expected, r.Category, r.Change, r.Reason)
	}
	fmt.Fprintln(&md, "## Explanation counts")
	for _, key := range []string{"unchanged pass", "unchanged failure", "fail to pass", "pass to fail", "unassessed", "missing or invalid", "no baseline"} {
		fmt.Fprintf(&md, "\n- %s %d", key, counts[key])
	}
	b, err := json.MarshalIndent(struct {
		Version string
		Counts  map[string]int
		Results []result
	}{version, counts, rows}, "", "  ")
	if err != nil {
		return err
	}
	if err = os.Mkdir(out, 0700); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(out, "results.json"), b, 0600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "results.md"), []byte(md.String()+"\n"), 0600)
}

func main() {
	input := flag.String("input", "", "directory of saved Markdown reports and optional cell files")
	out := flag.String("out", "", "new output directory")
	dir := flag.String("cases", "accuracy/cases", "case definitions")
	name := flag.String("case", "", "case name for a single-case directory")
	single := flag.String("report", "", "single report for accuracy.sh")
	prose := flag.String("prose", "", "standalone explanation for explain_check")
	flag.Parse()
	if *single != "" {
		r := result{Case: *name}
		r.evaluate(*single, *dir)
		if r.Category == "unassessed" {
			r.Diagnosis = "NONE"
		}
		fmt.Printf("%s\t%s\t%s\t%s\n", r.Diagnosis, r.Explanation, version, r.RulesSHA256)
		return
	}
	if *prose != "" {
		data, err := read(*prose)
		rulesData, e := read(filepath.Join(*dir, *name+".yaml"))
		rules, re := parseRules(rulesData)
		if err != nil || e != nil || re != nil {
			fmt.Println("unassessed: unreadable input")
			return
		}
		if strings.Contains(data, "# Incident report: ") {
			r := result{Case: *name}
			r.evaluate(*prose, *dir)
			fmt.Println(r.Explanation)
			return
		}
		fmt.Println(rules.score(section{why: strings.Split(data, "\n")}))
		return
	}
	if err := batch(*input, *out, *dir, *name); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
