# Changelog

What changed in each release. Newest first. How versions work: [docs/SUPPORT.md](docs/SUPPORT.md).

## Unreleased

**Fixed**
- A "bad configuration" answer that quotes no evidence at all now also becomes "cannot tell", with the model's guess kept in the notes. Until now only an answer whose quotes came from the wrong place was stopped, and one with no quote was kept at lower confidence. That did not match what 0.3.0 says. The published accuracy scorecard predates this change.

**New**
- `--save-tool-output DIR`: also saves the masked tool output of a cluster investigation, one numbered file per tool call, in a new or empty folder only you can read. The end-of-run note says where it went. It is refused with `--log-file` and with `--server`, and a folder that already has files is refused before anything runs.
- `make accuracy` now keeps the rule-based run's tool output and the true causes for it (`ACC_SAVE=0` keeps `accuracy/RESULTS.md` untouched), and `make laya-probe` tests a local classifier on that data for free. Laya was tested this way and not adopted: see docs/LAYA.md.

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
