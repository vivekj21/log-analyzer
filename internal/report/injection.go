package report

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// The system prompt tells the model to describe any instructions it found hidden in logs, events or
// configuration under a heading "Possible prompt injection". A person reading the report needs to see
// that, but the description can quote the attacker, so it is shortened and made harmless first: links
// and addresses are removed, so a hostile line cannot get a link or a command into the report this way.

const maxInjectionChars = 240

var (
	urlRe     = regexp.MustCompile(`(?i)\b(?:https?|ftp)://\S+|\bwww\.\S+`)
	spaceRe   = regexp.MustCompile(`\s+`)
	noInjRe   = regexp.MustCompile(`(?i)^\W*(none|n/a|nothing|not applicable|not detected|no\b)`)
	markupSep = strings.NewReplacer("`", "", "<", "", ">", "", "![", "[", "](", "] (")
)

// injectionNote returns the report note for the model's description, or "" when the model said there
// was nothing.
func injectionNote(text string) string {
	t := strings.TrimSpace(text)
	if t == "" || noInjRe.MatchString(t) {
		return ""
	}
	t = urlRe.ReplaceAllString(t, "[link removed]")
	t = markupSep.Replace(t)
	t = strings.TrimSpace(spaceRe.ReplaceAllString(t, " "))
	if utf8.RuneCountInString(t) > maxInjectionChars {
		cut := 0
		for i := 0; i < maxInjectionChars; i++ {
			_, w := utf8.DecodeRuneInString(t[cut:])
			cut += w
		}
		t = strings.TrimSpace(t[:cut]) + "…"
	}
	return "The collected data contained text that tried to give instructions to the AI. It was not followed. The AI described it as: \"" + t + "\""
}
