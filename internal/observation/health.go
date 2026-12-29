package observation

import (
	"regexp"
	"strings"
)

// ReadyPod recognizes the standard kubectl NAME READY STATUS RESTARTS columns.
// A Running phase alone does not establish readiness.
func ReadyPod(line string) bool {
	f := strings.Fields(line)
	if len(f) < 4 || f[2] != "Running" || f[3] != "0" {
		return false
	}
	ready, total, ok := strings.Cut(f[1], "/")
	return ok && ready == total && positiveCount.MatchString(total)
}

var positiveCount = regexp.MustCompile(`^[1-9][0-9]*$`)

var healthConflict = regexp.MustCompile(`(?i)\b(?:unhealthy|notready|not ready|(?:containers)?ready\s*[:=]?\s*false|` +
	`probe (?:failed|failure|timed out)|failed (?:readiness |liveness |startup )?probe|` +
	`crashloopbackoff|imagepullbackoff|errimagepull|oomkilled|outofmemoryerror|out of memory|error|evicted|fatal|` +
	`connection refused|context deadline exceeded|deadlock detected|no space left on device|enospc|` +
	`restart count:\s*[1-9]\d*|state:\s*(?:waiting|terminated)|diskpressure\s+true)\b|\bpanic:|` +
	`(?:\bHTTP(?:/\S+)?|/healthz?|/readyz?)\s+5\d\d\b`)

// ConflictingHealth is a veto, never a diagnosis. It is intentionally
// conservative when a failure and a success appear in the same snapshot.
func ConflictingHealth(text string) bool { return healthConflict.MatchString(text) }

// ClearEventLine recognizes kubectl empty results and timestamped Normal rows.
// The report additionally checks every row of the actual event response.
func ClearEventLine(line string) bool {
	return clearEvent.MatchString(strings.Join(strings.Fields(line), " "))
}

var clearEvent = regexp.MustCompile(`(?i)^(?:no events found(?: for service [a-z0-9.-]+)?|` +
	`no (?:events|resources) found in [a-z0-9.-]+ namespace\.?|[0-9][0-9dhms]* normal \S+ \S+.*)$`)
