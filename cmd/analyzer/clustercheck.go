package main

import (
	"fmt"
	"os"
	"os/exec"
	"time"
)

// checkClusterMode stops with a plain message when a cluster investigation cannot work, before anything starts.
func checkClusterMode(since string, dryRun bool, llmMode string) {
	if d, err := time.ParseDuration(since); err != nil || d <= 0 {
		fmt.Fprintf(os.Stderr, "--since must be a length of time like 30m, 2h or 24h (got %q).\n", since)
		os.Exit(2)
	}
	if dryRun || llmMode == "replay" {
		return
	}
	if _, err := exec.LookPath("kubectl"); err != nil {
		fmt.Fprintln(os.Stderr, "kubectl was not found on this computer, and a cluster investigation needs it.")
		fmt.Fprintln(os.Stderr, "Install it (https://kubernetes.io/docs/tasks/tools/) and check that it reaches your cluster:  kubectl get pods")
		fmt.Fprintln(os.Stderr, "No cluster? Analyze a log file instead:  log-analyzer --log-file app.log")
		os.Exit(1)
	}
}
