package main

// dryRunNote is printed before the report of a --dry-run. Without it a dry run looks like a failed
// investigation: nothing was read from the cluster, so the report can only say it cannot tell.
const dryRunNote = `
DRY RUN: no command was run and nothing was read from your cluster.
The lines starting with [Executor] above are the kubectl commands that would run (they only read).
The report below has no real data, so "cannot tell" is expected. Run the same command again
without --dry-run to get the real answer.
`
