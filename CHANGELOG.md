# Changelog

What changed in each release. Newest first. How versions work: [docs/SUPPORT.md](docs/SUPPORT.md).

## 0.5.1

Use 0.5.1 for the [diagnostic and evaluation changes below](#050).
The 0.5.0 container was published, but the binary job selected the
release candidate tag and failed. The release workflow now selects the
triggering tag explicitly.

The minimal image includes local Git commands, CA certificates and kubectl.
It omits BusyBox, OpenSSL, shell hooks and Git network helpers.
The image builds kubectl from Kubernetes
v1.37.4 source with golang.org/x/net v0.64.0 and OpenTelemetry trace v1.47.0.
The client reports
`v1.37.4+la.1` to distinguish this build from the upstream binary.

## 0.5.0

### Diagnostic reliability

- Kubernetes probe diagnoses now require matching pod status and probe events. If the report cannot verify the supporting event, it returns `CANNOT_DETERMINE` with low confidence and clears the advice. A symptom or a namespace-wide observation alone cannot establish the cause.
- The k3d end-to-end tests wait for the expected fault to appear before checking the diagnosis. This separates slow fault setup from a wrong diagnosis.

### Evaluation transparency

- The explanation checklist now distinguishes assertions from denials and quoted evidence. Cached reports are scored again with the current checklist.
- [Rescore saved cluster reports offline](accuracy/README.md#rescore-saved-cluster-reports-offline) without a cluster or provider. Compare category and explanation results separately. Keep the original reports, case files and run markers so you can reproduce a score using the recorded evaluator version and file hashes.

### Remaining limitations

Probe evidence can be missing or stale. An inconclusive report does not establish that the workload is healthy. The checklist tests specific claims and cannot establish that an explanation is correct in every respect. Some original reports were unavailable, so the [historical scores](accuracy/RESULTS.md) retain their original methodology. The synthetic example demonstrates a scoring correction and provides no estimate of model improvement.

## 0.4.0

- The service exposes queue and outcome metrics at [GET /metrics](docs/PRODUCTION.md#monitoring-and-recovery). Release checks now include a vulnerability scan before publication and a hardened container startup test in CI.

### What to check before upgrading from 0.3.0

- **Reading a report?** [Quote checks and diagnostic support](docs/OUTPUT.md) are separate. Unsupported configuration and health claims become `CANNOT_DETERMINE`. The [built-in rules](docs/LIMITS.md#how-the-built-in-rules-read-critical-observations) also distinguish actual failures from negative or uncertain readings.
- **Investigating a cluster?** [Workload reads](docs/CLUSTER.md) depend on pod selection. Node descriptions now require explicit permission. [Masking](docs/DATA-FLOW.md) covers symptoms and alert text.
- **Connecting to a server?** Use final HTTPS addresses. The [REST client](docs/API.md) and [model clients](docs/CONFIG.md) refuse redirects and have separate options for remote HTTP. Model retries and long-log requests count towards [shared limits](docs/CONFIG.md#model-budgets).
- **Running the service?** An invalid batch of model tool requests stops with a partial report. Blocked sends can stop on cancellation. For an incomplete [Alertmanager delivery](docs/API.md), retry the whole group after the delay in the 503 response.
- **Testing changes?** [Offline scorecards](evals/README.md) separate local rules from replay. The Go toolchain and dependencies received security updates.

### Other changes

**Fixed**
- The rule-based collector chose the pod to describe from every pod table in the prompt, and with `--service` the first of them is the namespace's list, so with healthy-looking pods it could pick a pod of another workload (the first by name). It now chooses from the last table, the Service's own pods.
- With `--service`, the investigation now also lists every pod of the namespace (the list an investigation without `--service` already starts with), beside the Service. A failing call to another Service can only be told apart (a selector that matches nothing, or a workload that is not there) by what runs in the namespace. It names pods and their state, nothing else, and adds one `kubectl` read.
- The built-in rules now also look at the Service a failing pod tried to reach. When the logs name a host (`bad address 'catalog-svc:8080'`, or a `http://catalog-svc:8080` in an error line) that is a plain Service name in the same namespace, the collector describes that Service and lists the pods behind its selector, two extra `kubectl` reads, never outside the namespace. The rules' answer is unchanged; the output is kept as tool output.
- A timed-out investigation (`serve` mode) now really stops. Before, the model request and the `kubectl` call it had started kept running on the server's own clock: money and time were still spent, and the next queued investigation waited behind it. Each investigation now has its own cancel signal that reaches the analyzer and the fetcher, and work still queued for a stopped investigation is dropped.
- A quote the model credits to one tool (for example `get_events`) is now only counted as found if that tool printed it. The same words in another tool's output no longer count, and a tool that produced no output cannot be credited. The check is still "the quoted words are in the output": it does not show that the diagnosis follows from them.
- `--service` now reads the Service and uses its own selector to find the pods. If there is no such Service it falls back to the label `app=<name>` and says in the report that this was a guess. The report always says how many pods matched, including none, and which logs were read (pod, how many lines). Events are kept when they name the service or one of its pods.
- The built-in rules no longer call a log with no recognised problem a "Healthy Workload". The result is now "No Known Fault Found in the Data Collected", and it says that this is not proof of health.
- The built-in rules no longer stop at the first very long line (over 64 KiB). Lines after it used to go unchecked while the result looked complete.
- When a tool's output is too long, the start and the end are now kept and the middle is cut, with a note in the report. Before, only the first 1 MiB was kept, which for logs is the oldest part. The rule-based model now reads the last 1000 log lines of a pod, not 100.
- Model-written text in a report can no longer become a live link, image or HTML tag, and the suggested next command is labelled as the model's suggestion. In `--log-file` mode the model's answer is shown in a labelled, fenced block ("not checked against the log"). A partial report (the model ran out of rounds) is built by the same safe renderer as a finished one, and the model's raw unfinished answers are no longer pasted into it.
- A log file over 256 MiB given to `--log-file` is refused with a command to cut it down, instead of being read whole into memory.
- A "bad configuration" answer that quotes no evidence at all now also becomes "cannot tell", with the model's guess kept in the notes. Until now only an answer whose quotes came from the wrong place was stopped, and one with no quote was kept at lower confidence. That did not match what 0.3.0 says. The published accuracy scorecard predates this change.

- `make commit-results` now refuses a scorecard that has no model column. Before, a run where the model's API key was not set in the shell (so only the free rule-based baseline ran) could be committed and pushed as a "full run".
**New**
- `--save-tool-output DIR`: also saves the masked tool output of a cluster investigation, one numbered file per tool call, in a new or empty folder only you can read. The end-of-run note says where it went. It is refused with `--log-file` and with `--server`, and a folder that already has files is refused before anything runs.
- `make accuracy` now keeps the rule-based run's tool output and the true causes for it (`ACC_SAVE=0` keeps `accuracy/RESULTS.md` untouched), and `make laya-probe` tests a local classifier on that data for free. Laya was tested this way and not adopted: see docs/LAYA.md.
- `training/`: a separate experiment, not part of the product. `make gen-training-cases` writes 345 labelled broken apps (28 styles x 12 variants and one style, oom-exit, x 9, all 16 categories, none of them an accuracy case); `training/exam2/` holds 17 fresh hand-made held-out cases (`make exam2-evidence`); `make check-training-cases` and `make check-laya-dataset` check all of it for free (both are part of `make ci`); `make training-evidence` runs the cases in batches and keeps the tool output and the true cause of each, with no model and no key; `make laya-dataset` turns that into train, valid, exam and exam2 CSV files for Laya (a short digest per case that keeps the error-like log lines and drops the namespace and other names that give the answer away, plus rows that teach it to say `CANNOT_DETERMINE` when the logs are missing). A run on any other folder of cases never writes `accuracy/RESULTS.md`. The Kaggle notebook `training/laya_train_kaggle.ipynb` runs the training (a dry run, a positive control, three seeds, a fitted confidence) and reads Exam 2 once. See training/README.md.

## 0.3.0

Version 0.2.0 was never released (only the test version 0.2.0-rc1 was). This release holds everything since 0.1.0.

**Changes that can affect you**
- A "bad configuration" diagnosis (`CRASHLOOP_BAD_CONFIG`) must now quote at least one line that really came from the application's own logs. If it cannot, the report says it cannot tell and keeps the model's guess visible in the notes. You may see "cannot tell" where an earlier version gave a confident answer. That is on purpose: a guess is not a finding.
- The built-in rules now quote the line from the pod logs, not the same words found in the pod description.
- The report is built from the answer: answer first, quoted evidence checked against the tool output, what was ruled out, and the next command.
- A long log file is read whole, in parts of 50,000 characters, instead of cutting it. A file over the limit is not sent, and you are told.

- An empty log file is refused with a plain message. Before, it was reported as a healthy workload.
- A log that has error lines the built-in rules do not know is reported as "Errors found, cause not recognized", not as healthy.
- A wrong `--llm` value (for example a typo) is refused and the choices are listed. Before, it was accepted silently.
- A mistake in a flag prints the error and a one-line hint, not the whole help page.
- A cluster investigation checks first that `--since` is a length of time and that `kubectl` is installed, and says what to do if not.

**New**
- `log-analyzer serve` (a REST API) and `--server` to ask it with the usual flags; an Alertmanager webhook.
- The Helm chart can run the web service (`server.enabled`) with a token Secret and one read-only Role per listed namespace.
- Finished alert investigations can be posted to Slack or a webhook; people can rate reports; `log-analyzer ratings FILE` prints a scorecard.
- 41 more prompt-injection attack cases, with checks for planted links, commands and prompt leaks.
- New accuracy cases for applications that fail silently.
- `--mask-file`: your own masking rules (`text:` or `regex:` lines) for customer names, order numbers and so on. They only add masking, can only write `[REDACTED]`, and a bad file stops the run.
- Every report ends with a line that says where to report a wrong diagnosis.
- The Helm chart takes masking rules: `--set-file masking.rules=mask.txt` (kept in a Secret, mounted read-only), for the Job and the web service.
- A `--dry-run` says plainly that nothing was read from the cluster and that "cannot tell" is expected.
- Docs: a demo on a throwaway cluster, a checklist before team use, what each model service receives, and a support and release page. A "Wrong or unhelpful diagnosis" issue form.

**Security**
- The reported symptom (alert text or what a person typed) is cut to one line and marked as untrusted data.
- In log-file mode with an API key, the log text is marked as untrusted data with a fresh random token, as in cluster mode.

**Fixes**
- A tool name written in backticks is no longer counted as a quoted evidence line.
- The README starts with a two-minute first try with exact, copy-paste steps, and the demo on a throwaway cluster starts with a one-file download.

## 0.1.0

First public release.
