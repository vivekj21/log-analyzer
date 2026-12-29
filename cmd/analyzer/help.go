package main

import (
	"flag"
	"fmt"
	"os"
)

const helpText = `log-analyzer finds the likely root cause of an incident, from a log file or from a
Kubernetes cluster. The report is always shown on the screen. Saving it is optional.

USAGE
  log-analyzer --log-file FILE [options]       analyze a log file (no cluster needed)
  log-analyzer --namespace NAME [options]      investigate a Kubernetes cluster (needs kubectl)
  log-analyzer serve [options]                 run as a web service (REST API); see: log-analyzer serve --help
  log-analyzer rate ID right|partly|wrong      say whether a report was right (ratings make the scorecard)
  log-analyzer ratings FILE                    show the scorecard from a ratings file

EXAMPLES
  log-analyzer --log-file app.log                          try it: nothing is saved, nothing is sent
  log-analyzer --log-file app.log --output report.md       also keep a copy as a file
  log-analyzer --log-file app.log --git-repo ~/incidents   also commit it to a Git repository
  log-analyzer --namespace shop --service cart --api-key-file ~/.keys/gemini
  log-analyzer --server 127.0.0.1:8080 --namespace shop    ask a running "log-analyzer serve"

WHAT TO ANALYZE
  --log-file FILE      a raw log file to analyze
  --allow-cluster-reads  permit node descriptions, which can include other namespaces (off by default)
  --namespace NAME     Kubernetes namespace to investigate (default: default)
  --service NAME       the service or workload to look at (optional)
  --symptom TEXT       what you are seeing, in your own words
  --since DURATION     how far back to read logs and events, for example 30m, 2h, 24h (default 1h)

WHERE THE REPORT GOES (all optional, the screen always shows it)
  --output FILE, -o FILE   also save the report as a markdown file. A folder (or a value ending
                           in /) gets a new, named file. Any other value is the file to write
  --git                    also commit the report to a Git repository (needs git installed)
  --git-repo DIR           the repository to use; this also turns --git on
                           (with --git alone: ~/log-analyzer-incidents)
  --branch                 commit on a separate branch for each incident

AI MODEL (optional: without a key, built-in rules run and nothing leaves your computer)
  --api-key-file FILE  read the API key from a file only you can read (best way)
  --provider NAME      gemini (default), openai (any OpenAI-compatible server) or anthropic
  --model NAME         the model name (only Gemini has a built-in default)
  --base-url URL       server address for openai or anthropic, for example Groq or Ollama
  --allow-http         allow plain http to a model server on another machine (not encrypted)
  --gemini-key-file F  same as --api-key-file; kept for existing setups
  --llm MODE           live (default), heuristic (rules only, nothing sent), record, replay
  --mask-file FILE     extra masking rules, one per line: "text: Acme Corp" or "regex: CUST-[0-9]{6}".
                       They only add masking; the built-in masking always runs (env LOG_ANALYZER_MASK_FILE)
  --save-tool-output DIR
                       also save the tool output a cluster investigation collected (masked), one file
                       per tool call, into this new or empty folder, so you can see what the analysis
                       worked from. Treat the folder as sensitive
  --log-chunk-chars N  a long log file is read in parts of this many characters (default 50000)
  --log-max-parts N    the most parts to read (default 8). A longer log is not sent and you are told

ASKING A RUNNING SERVER (instead of investigating from this computer)
  --server ADDRESS     ask a running "log-analyzer serve", for example 127.0.0.1:8080. It takes the same
                       --namespace, --service, --symptom, --since and --output as a local run
  Remote addresses default to HTTPS. Loopback addresses default to HTTP. Redirects are refused.
  --allow-server-http  permit explicit remote http:// URLs, exposing the token and request in transit
  --token-file FILE    the token for that server, if it needs one (env LOG_ANALYZER_TOKEN_FILE also works)

OTHER
  --version            print the version and exit

TESTING AND LIMITS
  --dry-run            print the kubectl commands instead of running them (nothing is read, so the report has no real data)
  --timeout DURATION   stop after this long (default 10m)
  --recordings-dir D   where record and replay keep model answers (default recordings)
  --case-id ID         name for a recording

More: README.md and docs/CONFIG.md
`

// usage prints the grouped help text. It replaces Go's alphabetical flag list.
func usage() {
	if helpAsked(os.Args[1:]) {
		fmt.Fprint(flag.CommandLine.Output(), helpText)
		return
	}
	// A mistake in a flag: the error is already printed above. A page of help would push it off the screen.
	fmt.Fprintln(flag.CommandLine.Output(), "\nRun  log-analyzer --help  to see all options.")
}

// helpAsked says whether the person asked for the help text, as opposed to making a mistake.
func helpAsked(args []string) bool {
	for _, a := range args {
		if a == "-h" || a == "--help" || a == "-help" {
			return true
		}
	}
	return false
}

// noArguments says whether the program was started with nothing to do.
func noArguments() bool { return len(os.Args) == 1 }

const noArgumentsNote = `Nothing to analyze yet. Tell me what to look at, for example:

  log-analyzer --log-file app.log
  log-analyzer --namespace shop --api-key-file ~/.keys/gemini

Run with --help to see everything.
`
