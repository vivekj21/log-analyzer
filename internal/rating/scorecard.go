package rating

import (
	"fmt"
	"sort"
	"strings"
)

// Tally counts answers.
type Tally struct{ Right, Partly, Wrong int }

// Total is the number of ratings counted.
func (t Tally) Total() int { return t.Right + t.Partly + t.Wrong }

func (t *Tally) add(r string) {
	switch r {
	case Right:
		t.Right++
	case Partly:
		t.Partly++
	case Wrong:
		t.Wrong++
	}
}

// Card is the scorecard: how often the reports were right, and where they were not.
type Card struct {
	Reports    int // reports rated (a report rated twice counts once, with its latest rating)
	Lines      int // lines read
	Skipped    int // lines that could not be read
	All        Tally
	ByCategory map[string]Tally
	High       Tally // reports whose confidence was high
	Checked    Tally // evidence check: every quoted line was found
	NotChecked Tally // evidence check: anything else
	Models     []string
}

// MinTrusted is how many rated reports are needed before the percentages mean much.
const MinTrusted = 20

// Summarize builds the scorecard. When a report was rated more than once, the latest line wins.
func Summarize(entries []Entry, skipped int) Card {
	c := Card{Lines: len(entries) + skipped, Skipped: skipped, ByCategory: map[string]Tally{}}
	latest := map[string]Entry{}
	for _, e := range entries {
		latest[e.ID] = e
	}
	models := map[string]bool{}
	for _, e := range latest {
		c.Reports++
		c.All.add(e.Rating)
		cat := e.Category
		if cat == "" {
			cat = "UNKNOWN"
		}
		t := c.ByCategory[cat]
		t.add(e.Rating)
		c.ByCategory[cat] = t
		if strings.EqualFold(e.Confidence, "high") {
			c.High.add(e.Rating)
		}
		if e.EvidenceCheck == "verified" {
			c.Checked.add(e.Rating)
		} else {
			c.NotChecked.add(e.Rating)
		}
		if e.Model != "" {
			models[e.Model] = true
		}
	}
	for m := range models {
		c.Models = append(c.Models, m)
	}
	sort.Strings(c.Models)
	return c
}

func pct(n, of int) string {
	if of == 0 {
		return "-"
	}
	return fmt.Sprintf("%d%%", (n*100+of/2)/of)
}

func tallyLine(t Tally) string {
	return fmt.Sprintf("%d right, %d partly right, %d wrong", t.Right, t.Partly, t.Wrong)
}

// Format prints the scorecard as plain text.
func (c Card) Format() string {
	var b strings.Builder
	if c.Reports == 0 {
		b.WriteString("No ratings yet.\n\nA rating is one tap on a report: right, partly or wrong. Start the server with\n--ratings-file FILE, and rate a report with the links in its Slack message,\nor from a terminal:  log-analyzer rate ID right\n")
		if c.Skipped > 0 {
			fmt.Fprintf(&b, "\n%d lines of the file could not be read and were skipped.\n", c.Skipped)
		}
		return b.String()
	}
	noun := "reports"
	if c.Reports == 1 {
		noun = "report"
	}
	fmt.Fprintf(&b, "Scorecard: %d %s rated\n", c.Reports, noun)
	if len(c.Models) > 0 {
		fmt.Fprintf(&b, "Model: %s\n", strings.Join(c.Models, ", "))
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "Overall   %s of reports were right (%s)\n", pct(c.All.Right, c.Reports), tallyLine(c.All))
	if c.Reports < MinTrusted {
		fmt.Fprintf(&b, "          Only %d rated so far. Percentages are not reliable below about %d.\n", c.Reports, MinTrusted)
	}

	b.WriteString("\nBy kind of problem (the software's answer)\n")
	cats := make([]string, 0, len(c.ByCategory))
	for k := range c.ByCategory {
		cats = append(cats, k)
	}
	sort.Slice(cats, func(i, j int) bool {
		a, z := c.ByCategory[cats[i]], c.ByCategory[cats[j]]
		if a.Total() != z.Total() {
			return a.Total() > z.Total()
		}
		return cats[i] < cats[j]
	})
	for _, k := range cats {
		t := c.ByCategory[k]
		fmt.Fprintf(&b, "  %-28s %2d rated   %4s right   (%d partly, %d wrong)\n", k, t.Total(), pct(t.Right, t.Total()), t.Partly, t.Wrong)
	}

	b.WriteString("\nCan you trust the confidence label?\n")
	if c.High.Total() == 0 {
		b.WriteString("  No report said \"high confidence\" yet.\n")
	} else {
		fmt.Fprintf(&b, "  Reports that said \"high confidence\": %s right (%s)\n", pct(c.High.Right, c.High.Total()), tallyLine(c.High))
	}

	b.WriteString("\nDoes the evidence check help?\n")
	if c.Checked.Total() > 0 {
		fmt.Fprintf(&b, "  Every quoted line was found in the tool output: %s right (%d reports)\n", pct(c.Checked.Right, c.Checked.Total()), c.Checked.Total())
	}
	if c.NotChecked.Total() > 0 {
		fmt.Fprintf(&b, "  Not checked, or some lines missing:              %s right (%d reports)\n", pct(c.NotChecked.Right, c.NotChecked.Total()), c.NotChecked.Total())
	}
	if c.Skipped > 0 {
		fmt.Fprintf(&b, "\n%d lines of the file could not be read and were skipped.\n", c.Skipped)
	}
	b.WriteString("\n\"Right\" counts only the reports rated right. Partly right is shown separately, never added to right.\nA report rated twice counts once, with its latest rating.\n")
	return b.String()
}
