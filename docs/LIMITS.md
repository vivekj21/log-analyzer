# Known limits

Log Analyzer is an early release. This page lists what you should know before relying on it. The short version is in the README, under "Good to know".

## How much to trust a report
- **The AI can be wrong.** A person should review every report before acting on it. The scorecard in [accuracy/RESULTS.md](../accuracy/RESULTS.md) shows where it is right and where it is not.
- **The safety tests are small.** There are 8 hand-written prompt-injection cases, run on one model and one run. The model resisted them even without the code guards, so the guards are insurance, proven by deterministic tests.
- **Only Gemini has been attack-tested, and only on 8 attacks.** The OpenAI-compatible and Anthropic providers have not been run against them. A larger set of 41 attacks is written (`evals/attack-cases`) and the code defences are proven against all of them by free tests, but the run against a real model has not been done yet.

- **A long log is read in parts.** Nothing is cut off, but each part is read on its own and a last request combines the notes. A cause that needs lines from two different parts at once is seen only through the notes, and this has not been measured on real models yet.
- **"Quote found" is not "diagnosis proven".** The report checks that the words the model quoted appear in the output of the tool it named. A short quote can be part of a longer line. Separate [support checks](OUTPUT.md) apply to bad configuration and no fault. Other diagnoses still need your judgement.
- **"No known fault found" is not "healthy".** With `--log-file` and no AI model, the built-in rules only know a short list of faults. A log without one of them is reported as "No Known Fault Found in the Data Collected", not as a healthy workload.
- **Very long tool output is cut in the middle.** Output over 1 MiB keeps its first quarter and last three quarters, and the report says so. A cause inside the cut part is not seen. A log file over 256 MiB is refused: cut it to the part that covers the problem.
- **Model text is shown, not trusted.** In reports, HTML tags and link syntax in model-written text are neutralised, but a plain web address is still a plain address: do not open or run anything in a report without reading it. In `--log-file` mode with a model, the answer is in a fenced block marked "not checked against the log": its quotes are not checked against the log (that is planned, see the ROADMAP). Hostile log text can still influence what the model says; the safety tests measure whether the model resists, and do not yet test every place the text can be shown.

## Your data
- **Masking is pattern-based.** It covers secrets and email addresses. Unknown secret formats and other personal data can slip through. You can add your own rules for them (`--mask-file`); see [DATA-FLOW.md](DATA-FLOW.md).
- **In live mode, logs are sent to the model service you chose** and leave your environment, unless it runs on your own machine. Free tiers of some services may be read or used for training. Read [DATA-FLOW.md](DATA-FLOW.md) before using real data.
- **Reports are stored outside the repository** and are not backed up unless you push that folder.

## Your cluster
- **Data in the same namespace stays readable.** Run it with a read-only Kubernetes account (the Helm chart sets this up for you).
- **It suggests fixes and never applies them.** This is by design.
- **Not yet run on a production cluster.** The Helm chart and the Docker image passed tests on a local k3d cluster, with the rule-based model and with live Gemini.

- **`--service` finds pods through the Service's selector.** If no Service has that name, it guesses the label `app=<name>`, and the report says so. A workload labelled differently may show no pods. The [pod read policy](SECURITY.md#kubernetes-read-permissions) accepts this fallback only for an explicit Kubernetes NotFound response. Unknown or localized errors can leave the investigation without pod logs.
- **The rule-based model reads one pod, the newest 1000 log lines.** It can miss an earlier error or a second failing pod. The report says which pod and how many lines were read.

## Chat and ratings
- **Only Slack has a ready-made chat message.** Other chat tools (Microsoft Teams, Mattermost, Discord) get a plain JSON body and need a small bridge. Teams is used by more companies overall, so a Teams format is a likely next step.
- **Slack links, not buttons.** Slack incoming webhooks cannot show real buttons, so people tap links that open a small page. Real buttons need a Slack app, which is not built yet.
- **Ratings are only as good as the people giving them.** A few ratings prove little: the scorecard says so below 20.
- **Reports and rating links live in memory** (7 days for ratings, 1 hour for reports), so a restart closes them. The ratings file is kept.
- **No login on the rating page.** The key in the link is its only credential. Put TLS in front of the service.

## Running it
- **Model names expire.** Keep `--model` current. Free tiers have low limits.
- **The REST API (`log-analyzer serve`) is new.** It runs one investigation at a time, keeps reports in memory for an hour, speaks plain HTTP (put TLS in front of it when you open it to the network) and has not run against a production cluster. See [API.md](API.md).
- **Enterprise features are planned, not built:** an audit trail, per-user access control, an approval workflow and shared report storage. See [ROADMAP.md](ROADMAP.md).

## How the built-in rules read critical observations

Log files and Kubernetes investigations share checks for memory failures and runtime errors.
Log-file analysis also checks disk and restart failures. The Kubernetes heuristic still uses
a restart loop to decide what to inspect. The loop alone cannot establish a configuration error.

- A JVM heap error, a pod reason of `OOMKilled`, a panic with a message or a failed write
  reporting `no space left on device` can support a finding. Exit 137, a signal or a stack
  trace heading alone cannot identify the cause.
- The rules distinguish negative statements and zero or false counters from uncertain
  observations such as an unknown status or a time window with no reading. Neither supports
  a critical diagnosis. A generic error summary may still appear.
- In a pod table, the number after the status is the restart count. A zero there does
  not cancel an explicit termination reason. A positive historical counter shows an
  occurrence, but cannot prove the fault is still active.

These are English patterns with up to 128 bytes of context on either side of a match
and up to six preceding words for qualifiers. Separate observations with a new line,
comma or semicolon. Distant qualifiers, lists, quoted examples, unusual counter formats
and multiline conditions may be misread. The rules do not join separate JSON condition
fields or correlate events across workloads. Check the cited text and current pod state.

For example, `OOMKilled observed=false` and `panic events in last 5 minutes: 0`
are negative. In `ENOSPC=0; write: no space left on device`, the second observation
still reports a disk failure. The rules examine up to ten counter fields.
For JSON disk pressure checks, keep the `DiskPressure` condition and its
`"status":"True"` in the same object on one line. The object can appear alone,
under `conditions` or under `status.conditions`.
