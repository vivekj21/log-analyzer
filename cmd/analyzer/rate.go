package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"k8s-log-analyzer/internal/rating"
)

const rateHelp = `log-analyzer rate tells a running server whether a report was right. The ratings
become the scorecard (see: log-analyzer ratings --help).

USAGE
  log-analyzer rate ID right|partly|wrong [--note TEXT] [--server ADDRESS] [--token-file FILE]

ID is the report id: the last line of a chat message, or the "id" field of a report.
--server and --token-file work as for a report (env LOG_ANALYZER_SERVER, LOG_ANALYZER_TOKEN_FILE).
Remote servers default to HTTPS. --allow-server-http permits an explicit remote http:// URL and exposes the token and rating in transit. Redirects are refused.
The server must have been started with --ratings-file.

EXAMPLE
  log-analyzer rate 3f9a0c1d22b7e5a4 wrong --note "it was the database, not the config"
`

const ratingsHelp = `log-analyzer ratings shows the scorecard: how often the reports were right, by kind of problem,
and whether the confidence label and the evidence check can be trusted.

USAGE
  log-analyzer ratings FILE

FILE is the ratings file of a server started with --ratings-file. It needs no server and no cluster,
and it holds no log text, so a copy can be shared. To read it inside a cluster:
  kubectl exec deploy/RELEASE -- log-analyzer ratings /ratings/ratings.jsonl
`

var reportID = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)

// shortVersion is the version and commit, for the ratings file.
func shortVersion() string {
	f := strings.Fields(versionString())
	if len(f) < 2 {
		return "dev"
	}
	v := f[1]
	if i := strings.Index(versionString(), ", commit "); i >= 0 {
		c := strings.Fields(strings.TrimPrefix(versionString()[i:], ", commit "))
		if len(c) > 0 {
			v += "+" + strings.TrimRight(c[0], ",)")
		}
	}
	return v
}

// runRate is `log-analyzer rate ID right|partly|wrong`. It returns the exit code.
func runRate(args []string) int {
	fs := flag.NewFlagSet("rate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	allowHTTP := fs.Bool("allow-server-http", false, "")
	server := fs.String("server", os.Getenv("LOG_ANALYZER_SERVER"), "")
	tokenFile := fs.String("token-file", "", "")
	note := fs.String("note", "", "")
	fail := func(msg string) int {
		fmt.Fprintln(os.Stderr, msg)
		return 2
	}
	// Go stops reading flags at the first word that is not a flag. People write the id and the
	// answer first, so read flags before and after them.
	var words []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			if err == flag.ErrHelp {
				fmt.Print(rateHelp)
				return 0
			}
			return fail("Cannot read the options: " + err.Error() + "\n\n" + rateHelp)
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		words = append(words, rest[0])
		args = rest[1:]
	}
	if len(words) != 2 {
		return fail("Say which report and what you think of it, for example:\n  log-analyzer rate 3f9a0c1d22b7e5a4 right\n\n" + rateHelp)
	}
	id, value := words[0], words[1]
	if !reportID.MatchString(id) {
		return fail(fmt.Sprintf("%q is not a report id. It is the short code at the end of the chat message.", id))
	}
	if !rating.Valid(value) {
		return fail(fmt.Sprintf("%q is not an answer. Use right, partly or wrong.", value))
	}
	if *server == "" {
		return fail("Say which server: --server 127.0.0.1:8080 (or set LOG_ANALYZER_SERVER).")
	}
	base, err := normalizeServer(*server, *allowHTTP)
	if err != nil {
		return fail(err.Error())
	}
	token := loadToken(*tokenFile)
	body, _ := json.Marshal(map[string]string{"rating": value, "note": *note})
	req, err := http.NewRequest(http.MethodPost, base+"/v1/investigations/"+url.PathEscape(id)+"/rating", bytes.NewReader(body))
	if err != nil {
		return fail("Invalid --server address.")
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := restClient(30 * time.Second).Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Cannot reach the server at %s.\nIs it running? Start it with:  log-analyzer serve\n", base)
		return 1
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, explainReply(resp.StatusCode, out, resp.Header.Get("Retry-After")))
		return 1
	}
	fmt.Printf("Recorded: report %s was %s. Thank you.\n", id, value)
	return 0
}

// runRatings is `log-analyzer ratings FILE`. It returns the exit code.
func runRatings(args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "-help") {
		fmt.Print(ratingsHelp)
		return 0
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprint(os.Stderr, "Give the ratings file, for example:\n  log-analyzer ratings ratings.jsonl\n\n"+ratingsHelp)
		return 2
	}
	entries, skipped, err := rating.Read(args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "Cannot read %s: %v\nThe file is the one given to the server with --ratings-file.\n", args[0], strings.TrimPrefix(err.Error(), "open "+args[0]+": "))
		return 1
	}
	fmt.Print(rating.Summarize(entries, skipped).Format())
	return 0
}
