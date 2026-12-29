# Configuration

Model credentials are API keys. Do not supply OAuth tokens as API keys. Any future OpenAI OAuth support must bind tokens to the approved OpenAI endpoint and reject custom base URLs.

| Setting | Where | Default | Meaning |
|---|---|---|---|
| `--provider` | flag / `LLM_PROVIDER` | `gemini` | `gemini`, `openai` (any OpenAI-compatible server) or `anthropic`. |
| `--model` | flag / `LLM_MODEL` | Gemini only: built-in | Model name. Required for `openai` and `anthropic`. |
| `--base-url` | flag / `LLM_BASE_URL` | the service's own | Use the final base URL for `openai`/`anthropic`. All model providers refuse redirects, even with `--allow-http`. Use HTTPS. HTTP is allowed by default only for `localhost` or a literal loopback IP. |
| `--allow-server-http` | flag only, including `rate` | off | Allows an explicit remote HTTP URL for [REST calls](API.md). The bearer token and diagnostic text travel unencrypted. Redirects remain blocked. |
| `--allow-http` | flag / `LLM_ALLOW_HTTP=true` | off | Allows plain HTTP to a remote model server (for example a server inside your cluster). Key and logs are then not encrypted in transit. |
| `--mask-file` | flag (also `serve`) / `LOG_ANALYZER_MASK_FILE` | none | A file of extra masking rules, one per line: `text: Acme Corp` or `regex: CUST-[0-9]{6}`. See "Your own masking rules" in [DATA-FLOW.md](DATA-FLOW.md). In the Helm chart: `masking.rules` or `masking.existingSecret` ([HELM.md](HELM.md)). With `--server`, an explicit `--mask-file` requires `--symptom` and masks only that field before transmission. The server applies its own rules independently. |
| `--log-chunk-chars` | flag | `50000` | Log-file mode with a model: a long log is read in parts of this many characters (at least 1000). Parts end at a line end. |
| `--log-max-parts` | flag | `8` | The most parts to read. A longer log is not sent at all and you are told; raise this to read it. Each part is one request, plus one to combine the notes. |
| `--api-key-file` | flag | none | Read the API key from this file. Best choice: see "Where the key comes from". |
| `LLM_API_KEY_FILE` | environment | none | Same as the flag, as a variable (the Helm chart uses this). |
| `LLM_API_KEY` | environment | none | The key as plain text, for any provider. |
| `OPENAI_API_KEY`, `ANTHROPIC_API_KEY` | environment | none | Used only by their own provider. |
| `--gemini-key-file` | flag | none | Older name for `--api-key-file`; only with `--provider=gemini`. |
| `GEMINI_API_KEY_FILE` | environment | none | Older name for `LLM_API_KEY_FILE`; only with `--provider=gemini`. |
| `GEMINI_API_KEY` | environment | none | Gemini key as plain text. Simple, but easier to leak than a file. Never put it in code. |
| `GEMINI_MODEL` | environment | see `internal/llm/defaults.go` | Model name. `--model` overrides it. |
| `--output`, `-o` | flag | none | Also save the report as a markdown file. An existing folder, or a value ending in `/`, gets a new named file; any other value is the file to write (replaced if it exists). The report is always shown on the screen too. |
| `--allow-cluster-reads` | local investigation or `serve` flag | off | Permits node descriptions, including information from other namespaces. Applies to every client of that server. Cannot be set through `--server` or an API request. See [read permissions](SECURITY.md#kubernetes-read-permissions). |
| `--save-tool-output` | flag | none | Also save the tool output a cluster investigation collected (masked) into this new or empty folder, one numbered file per tool call, so you can see what the analysis worked from. Refused with `--log-file` (the log is the input) and with `--server`. The folder is private to you; treat it as sensitive. |
| `--git` | flag | off | Also commit the report to a Git repository. Needs `git` on your PATH. `--git=false` always wins. |
| `--git-repo` | flag | `~/log-analyzer-incidents` (with `--git`) | The Git repository for the commit. Giving this flag turns `--git` on. |
| `--branch` | flag | off | Commit on a new branch for each incident instead of the current branch. |
| `LOG_ANALYZER_MAX_CALLS` | environment | 30 | Logical model turns per investigation. |
| `LOG_ANALYZER_MAX_TOKENS` | environment | 400000 | Tokens per investigation. |
| `LOG_ANALYZER_MAX_TOTAL_TOKENS` | environment | 4000000 | Accounted tokens across investigations on one live model client. |
| `LOG_ANALYZER_BREAKER_FAILURES` | environment | 5 | Failed calls in a row before pausing. |
| `LOG_ANALYZER_BREAKER_COOLDOWN_SECONDS` | environment | 60 | Length of the pause. |

## Model budgets

One log file is one job. Its chunks, tool follow-ups and final summary share the same turn and token allowances even though each chunk has a separate conversation. With the default 30 turns, 29 chunks plus a summary fit if no follow-ups are needed. Zero disables the corresponding limit.

Each HTTP attempt, including a retry within a turn, reserves one estimated input token per four bytes of serialized JSON, rounded up. This includes history and tool definitions. The client refuses dispatch if the estimate exceeds either remaining allowance. A positive provider token total replaces the successful attempt’s estimate. Failed attempts and replies with missing or zero usage keep their estimates. The `[Budget]` logs show turn and attempt counts, estimates and reported usage separately. Reported token fields exclude fallback estimates.

These are **soft accounting thresholds**. Tokenization varies, output is unknown before dispatch, and concurrent responses can push usage above a threshold. Restarting the client resets its counters. Other clients and replicas have independent budgets. For financial controls, configure and verify enforced spending limits or quotas with your provider. A billing alert alone cannot stop requests.

## Where the report goes
The report is always shown on the screen (standard output). Messages and warnings go to standard error, so `log-analyzer ... > report.md` holds only the report.

Saving is optional: `--output` writes a markdown file, and `--git` or `--git-repo` commits to Git. If either fails (no `git` installed, a folder that cannot be written), one warning is printed, the report on the screen stays complete, and the warning does not change the exit code.

At the end of every run a short note, also on standard error, says where things went: the report, the file, the tool output (only if you asked with `--save-tool-output`), the Git commit, and whether any log text was sent to a model service. It suggests `--output` or `--git-repo` only when you did not use them. Running the program with no arguments prints a short "how to start" message and exits with code 2. `--help` lists every flag, grouped by purpose.

## Where the key comes from
Checked in this order; the first one that has a key wins:
1. `--api-key-file`
2. `--gemini-key-file` (Gemini only)
3. `LLM_API_KEY_FILE`
4. `GEMINI_API_KEY_FILE` (Gemini only)
5. `LLM_API_KEY`
6. the provider's own variable: `GEMINI_API_KEY`, `OPENAI_API_KEY` or `ANTHROPIC_API_KEY`

The Gemini-named sources are skipped for other providers, so a Gemini key can never be sent to another service by mistake.

If a key file is named but is missing, empty, or holds more than just the key, the program stops with a clear message. It does **not** quietly use another source, because that could be a different key. A key file readable by all users gets a warning (use mode 0400 or 0440). The key is never printed or logged. `kubectl`, which the tool starts as a child process, does not receive any `GEMINI_*`, `LLM_*`, `OPENAI_*` or `ANTHROPIC_*` variable.

A file works with any secret tool, because they can all write one:
- **Kubernetes Secret:** mount it as a volume. The Helm chart does exactly this in live mode (read-only, mode 0440).
- **HashiCorp Vault / OpenBao:** Vault Agent can render a secret to a file in the pod.
- **Google, AWS or Azure secret managers:** the Secrets Store CSI driver mounts them as files, or External Secrets Operator copies them into a Kubernetes Secret.
- **SOPS:** decrypt to a file at deploy time (`sops -d`).

A new source (for example a cloud secret manager called directly) is one small Go type that implements `creds.Provider`; see `internal/creds`.

A value of 0 turns a limit off. Idle per-investigation state is dropped after 2 hours.

## Commands
- `make ci`: the full check, same as GitHub. Free, needs no key.
- `make check-model`: can my key use this model?
- `make eval-live`: re-record the attack tests on the current model (costs money).
- `make hooks`: run `make ci` before every `git push`.
- `make docker-build`, `helm install ...`: see `deploy/helm/log-analyzer`.
