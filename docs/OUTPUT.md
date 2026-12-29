# Reports and saving them

Back to the [README](../README.md).

## Read a cluster report

Start with the category, then read **Evidence** and **Notes**. Check which pods matched and whose logs were read.

| What you see | What to check |
|---|---|
| A verified quote | The words appeared in the tool output. Read the surrounding lines to see what they mean. |
| `CRASHLOOP_BAD_CONFIG` | Look for a configuration error in the application's logs. A restart or an error message in a startup command alone is insufficient. |
| `NO_FAULT` | The workload passed the [pod, event and applicable Service checks](API.md#reading-the-evidence). A request can still fail. Test the operation that triggered the alert. |
| `CANNOT_DETERMINE` | The investigation could not establish a cause. Check for missing logs, failed reads or a partial report before retrying. |

**Diagnostic support** tells you whether a rule checked the original answer. Only bad configuration and no fault have these rules. If a check rejects the answer, the report says `CANNOT_DETERMINE` and keeps the original claim in the notes. Treat `not_assessed` as a suggestion to investigate.

With `--log-file`, the model's quotes are unchecked. Compare them with the original file. [How the built-in rules read a log](LIMITS.md#how-the-built-in-rules-read-critical-observations).

## Keep the results

The report is always shown on the screen. Saving it is your choice:

| I want to | Add this | Needs |
|---|---|---|
| keep a copy as a markdown file | `--output report.md` (or `-o`) | nothing |
| keep copies in a folder, one new file per run | `--output reports/` | nothing |
| commit the report to a Git repository | `--git-repo ~/incidents` | `git` installed |
| commit to the default repository, `~/log-analyzer-incidents` | `--git` | `git` installed |
| commit on a separate branch per incident | `--git-repo ~/incidents --branch` | `git` installed |

- A folder (an existing one, or a value ending in `/`) gets a new, named file each time and never overwrites an older one. Any other value is the exact file to write, and it is replaced if it exists.
- `--git-repo` also turns `--git` on. If the folder is not yet a Git repository, it is set up for you. `--git=false` always wins.
- If saving or committing fails (for example `git` is not installed), you get one clear warning, the report on the screen is still complete, and the warning does not change the exit code. The note at the end says "NOT saved" or "NOT committed" so you cannot miss it.

## What is in each report

The screen output and an `--output` file hold the same text: the issue, severity, root cause and recommendations. A Git commit holds a file named `YYYY-MM-DD-<severity>-<slug>.md` with the severity, root cause, evidence and recommendations, committed as `incident(P1): <title>`. Add `--branch` to commit on a separate branch.

The AI puts each cause into one category from a fixed list (the list is in `internal/llm/model.go`), for example out of memory, bad settings, image pull failure, failing health check, database lock or no fault. If it cannot tell, it says so (`CANNOT_DETERMINE`) instead of guessing. If the model forgets to name a category, it is asked once; if it still gives none, the report says `CANNOT_DETERMINE`.
