package main

import (
	"log"

	"k8s-log-analyzer/internal/redact"
)

// loadMaskFile reads the extra masking rules (--mask-file) and switches them on for the whole run.
// A file that cannot be used stops the program: running without the masking you asked for would be unsafe.
// Only the number of rules is printed, never the rules, because a rule can itself be sensitive.
func loadMaskFile(path string) {
	if path == "" {
		return
	}
	rules, err := redact.LoadRulesFile(path)
	if err != nil {
		log.Fatalf("--mask-file: %v", err)
	}
	redact.SetExtra(rules)
	log.Printf("[Masking] %d extra masking rule(s) loaded. The built-in masking always runs as well.", rules.Len())
}
