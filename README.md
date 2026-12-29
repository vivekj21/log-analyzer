<h1 align="center">Log Analyzer</h1>

<p align="center">
<b>Finds the root cause when software on Kubernetes has errors or is failing.</b><br/>
It reads your logs and cluster details, explains the cause in plain words, and cannot change anything.
</p>

<p align="center">
<a href="https://github.com/vivekj21/log-analyzer/actions/workflows/ci.yml"><img src="https://github.com/vivekj21/log-analyzer/actions/workflows/ci.yml/badge.svg" alt="ci status"/></a>
<a href="https://github.com/vivekj21/log-analyzer/actions/workflows/e2e.yml"><img src="https://github.com/vivekj21/log-analyzer/actions/workflows/e2e.yml/badge.svg" alt="end-to-end status"/></a>
</p>

> **Built to be safe: read-only.** It can look at your cluster to diagnose problems, but it cannot change anything in it. Even if the AI is wrong or tricked, it can only run a short list of read-only commands.

## What it is

When software deployed on Kubernetes has errors or is broken, someone has to read through logs and cluster details to find out why. That reading takes time, often at night. Log Analyzer does the first round of it for you.

- **You give it** a log file, or the name of a namespace in a live cluster.
- **You get** a short report in plain words: what most likely went wrong, how urgent it is, and what to try next.
- **It only reads.** It never changes anything. Fixes come as text suggestions, and a person decides.

It works in two ways. With an **AI model**, it gives the best answers. The model can be a hosted service you choose, or one you run yourself, so nothing has to leave your own network. Without a model, simple built-in rules give a rougher answer, and nothing leaves your computer.

## What a report looks like

The top of a report, from the built-in rules (no AI model, no key):

```
## Autonomous Log Analysis
- **Diagnosed Issue:** Container Termination via OOM (Out Of Memory)
- **Severity:** P0
- **Root Cause Deduction:** Application memory usage exceeded Kubernetes pod resource limits or JVM/Runtime max heap.
```

`P0` is the most urgent level.

## Why trust it

- **It cannot change your cluster.** It cannot restart a pod, delete anything, scale a service, edit a setting or take anything down. It runs only a short list of read-only commands, with no shell, and a test fails if a write command is ever added.
- **Your data stays with you.** Nothing is sent to an AI service unless you set one up, and you choose which. A model you run yourself keeps everything inside your own network. Secrets and email addresses are masked first. See [docs/DATA-FLOW.md](docs/DATA-FLOW.md).
- **Logs and alert text are treated as data, never as orders.** It was tested against 8 prompt-injection attack cases, all defended (on Gemini). More: [docs/SECURITY.md](docs/SECURITY.md).
- **Quoted evidence is checked.** In an investigation report, every line quoted as evidence is looked up in what the tools really returned, and the report says if some were not found.
- **It publishes its score, including where it fails:** [accuracy/RESULTS.md](accuracy/RESULTS.md).
- **Downloads can be verified.** Releases are signed, with build provenance and a software bill of materials: [docs/INSTALL.md](docs/INSTALL.md#verify-a-download).
- **Ratings stay in your deployment.** They are never sent to a central place.

## Try it in 2 minutes

Want to see it on a log? One block of commands does it.

**1. Get the program and a sample log, and read it.** Open a terminal (on Windows, open WSL) and paste this whole block. It makes an empty folder, downloads the newest release for your computer, unpacks it, downloads a small sample log and reads it.

```bash
mkdir -p ~/log-analyzer-try && cd ~/log-analyzer-try
case "$(uname -s)_$(uname -m)" in
  Linux_x86_64) OS_ARCH=linux_amd64;;   Linux_aarch64) OS_ARCH=linux_arm64;;
  Darwin_arm64) OS_ARCH=darwin_arm64;;  Darwin_x86_64) OS_ARCH=darwin_amd64;;
esac
TAG=$(curl -sIL -o /dev/null -w '%{url_effective}' https://github.com/vivekj21/log-analyzer/releases/latest | sed 's|.*/tag/||')
curl -L -O "https://github.com/vivekj21/log-analyzer/releases/download/$TAG/log-analyzer_${TAG#v}_${OS_ARCH}.tar.gz"
tar xzf log-analyzer_*.tar.gz && ./log-analyzer --version
curl -L -o app.log https://raw.githubusercontent.com/vivekj21/log-analyzer/main/testdata/logs/01-jvm-heap-oom-crash.log
./log-analyzer --log-file app.log
```

You get a report on the screen that starts with `## Autonomous Log Analysis` and says `Container Termination via OOM (Out Of Memory)`. Before it, one line starts with `log-analyzer ` and a version: that is the whole install, one program and nothing else. Nothing is saved and nothing is sent anywhere: simple built-in rules do the work. Use your own log by changing `app.log` to its path.

If the download fails (`ls` shows no `.tar.gz` file, or your computer is not one of the four above), download the file by hand from the [Releases page](https://github.com/vivekj21/log-analyzer/releases) into this folder (which file: [docs/INSTALL.md](docs/INSTALL.md)) and run the last three lines. Stay in this folder for the next step.

**2. Add an AI model for a better answer.** Create a file named `key.txt` that holds only your API key, then run:

```bash
chmod 600 key.txt
./log-analyzer --log-file app.log --api-key-file key.txt
```

With a key, masked log text (secrets and email addresses hidden) is also sent to the AI service you choose. Gemini is the default; Groq, OpenAI, Claude and others work too: [docs/MODELS.md](docs/MODELS.md). A long log is not cut off: it is read in parts and the notes are combined ([docs/DATA-FLOW.md](docs/DATA-FLOW.md)).

*Tip:* to write `log-analyzer` instead of `./log-analyzer` from any folder, run `sudo mv log-analyzer /usr/local/bin/` once. The rest of this page writes `log-analyzer`.

## It can also

| You want to | Use | Details |
|---|---|---|
| Investigate a **live Kubernetes cluster** | `log-analyzer --namespace shop --service cart` (needs `kubectl`) | [docs/CLUSTER.md](docs/CLUSTER.md) |
| **Keep** the report as a file or a Git commit | `--output report.md`, `--git-repo ~/incidents` | [docs/OUTPUT.md](docs/OUTPUT.md) |
| Use **any AI model** | Gemini, OpenAI-compatible (Groq, Ollama, ...), Claude | [docs/MODELS.md](docs/MODELS.md) |
| Run it **inside Kubernetes** | Helm chart: a one-off Job, or an always-on service | [docs/HELM.md](docs/HELM.md) |
| Get the answer in **your team chat** (Slack) when an alert fires (Prometheus Alertmanager works out of the box) | `log-analyzer serve --notify-url-file FILE` | [docs/CHATOPS.md](docs/CHATOPS.md) |
| Learn **how often it is right** for your own systems | After each report, a person marks it **Right**, **Partly** or **Wrong** (one tap in Slack). A scorecard then shows how often it was right. The marks stay in your deployment. | [docs/RATINGS.md](docs/RATINGS.md) |
| **Hide your own sensitive words** (customer names, order numbers) before anything is sent, shown or saved | `--mask-file mask.txt`, a file with lines like `text: Acme Corp` or `regex: CUST-[0-9]{6}`. In Helm: `--set-file masking.rules=mask.txt` | [docs/DATA-FLOW.md](docs/DATA-FLOW.md) |
| See **exactly what the analysis worked from** | add `--save-tool-output DIR` to a cluster command: the masked output of every tool call, one file each, in a folder only you can read | [docs/CLUSTER.md](docs/CLUSTER.md) |
| See **which commands it would run**, without running them | add `--dry-run` to a cluster command | [docs/CLUSTER.md](docs/CLUSTER.md) |
| Call it from **scripts and dashboards** | `log-analyzer serve`, a REST API | [docs/API.md](docs/API.md) |

## All commands

| Command | What it does |
|---|---|
| `log-analyzer --log-file FILE` | Analyze a log file. No cluster needed. |
| `log-analyzer --namespace NAME --service NAME --symptom "what you see" --since 2h` | Investigate a live cluster (needs `kubectl`). Only `--namespace` is required. |
| `log-analyzer serve` | Run as a web service: REST API, Alertmanager webhook, chat posts. |
| `log-analyzer --server ADDRESS --namespace NAME` | Ask a running service from the command line. |
| `log-analyzer rate ID right\|partly\|wrong` | Say whether a report was right. |
| `log-analyzer ratings FILE` | Show the scorecard of how often it was right. |
| `log-analyzer --version`, `--help`, `serve --help` | The version, and every option. |

The options you will use most: `--output FILE` (also save the report), `--git-repo DIR` (also commit it), `--api-key-file FILE` (use an AI model), `--provider`, `--model`, `--base-url` (which model service), `--llm heuristic` (built-in rules only, nothing sent), `--mask-file FILE` (your own masking rules), `--dry-run`, `--since`, `--timeout`. Every option is listed by `--help` and in [docs/CONFIG.md](docs/CONFIG.md).

## How it works

```mermaid
flowchart LR
    IN(["Log file or<br/>live cluster"]) --> PR["Producer<br/>runs the investigation loop"]
    PR <--> FE["Fetcher<br/>10 read-only tools<br/>checked, no shell"]
    PR <--> AN["Analyzer<br/>the AI model decides what to look at next"]
    PR --> GS["GitOps Scribe<br/>writes the report"]
    GS --> OUT[("Report on screen<br/>optional file or Git commit")]
```

<details>
<summary>More: why it is agentic, and how it stays on a leash</summary>



An *agent* is a program that decides and acts, not just answers. Here, four of them work together:

```mermaid
sequenceDiagram
    participant AI as Analyzer AI
    participant G as Policy and checks
    participant K as Fetcher with kubectl
    loop Until it can name the cause
        AI->>G: Ask for a read-only tool
        alt Not allowed
            G-->>AI: DENIED with the reason
        else Allowed
            G->>K: Run it, no shell
            K-->>AI: Evidence with secrets masked
        end
    end
    AI->>AI: Conclude the root cause
```

- **It chooses its own next step.** The AI picks from the [permitted read-only tools](docs/SECURITY.md#kubernetes-read-permissions), reads what comes back, and asks for more until it can name the cause (multi-turn function calling).
- **Four agents, one loop.** Producer, Fetcher, Analyzer and GitOps Scribe pass typed messages, and a state machine keeps the investigation in order.
- **Autonomy with a leash.** Caps on tool calls (12), follow-up rounds (10), tokens and model calls, plus a circuit breaker after repeated failures. A model follow-up must request 1–12 tools and fit in the fetch queue (one call for an unbuffered queue). An invalid batch ends the investigation with a partial report before any call in that batch runs.
- **Guardrails in code, not hopes.** Every request passes a policy check before it runs: right namespace only, no ConfigMap reading by default, no repeated calls.
- **Tested like software.** 8 prompt-injection attack cases, all defended; a fake "obedient" AI that proves the code blocks forbidden requests; offline replay in CI.
- **A human decides.** Fixes are written as text suggestions. The approver denies every action by default.

</details>

## Good to know

Log Analyzer is an early release. A few habits keep you safe:

- **Review every report before acting.** The AI can be wrong. It suggests fixes and never applies them.
- **Run it with a read-only Kubernetes account.** The Helm chart sets this up for you.
- **Choose the mode for your data.** Masking covers secrets and email addresses, not everything (you can add your own rules with `--mask-file`). If your logs hold personal data, use the built-in rules (`--llm heuristic`) or a model server you run yourself. See [docs/DATA-FLOW.md](docs/DATA-FLOW.md).

**Where it is young.** It has been tested on local k3d clusters, not yet on a production cluster, and the prompt-injection tests have so far run on Gemini only. The built-in rules are a simple helper; for real answers use an AI model. Audit trail, approvals and access control are on the [roadmap](docs/ROADMAP.md). **Early testers are welcome:** try it on a test cluster and open an issue with what you find. The full list is in [docs/LIMITS.md](docs/LIMITS.md). **If a report is wrong, tell us:** choose "Wrong or unhelpful diagnosis" when you [open an issue](https://github.com/vivekj21/log-analyzer/issues/new/choose). Support and release rules: [docs/SUPPORT.md](docs/SUPPORT.md).

## Read next

[docs/CONFIG.md](docs/CONFIG.md) (every setting) · [docs/DATA-FLOW.md](docs/DATA-FLOW.md) (what leaves your computer) · [docs/ACCURACY.md](docs/ACCURACY.md) (how the score is made) · [docs/ROADMAP.md](docs/ROADMAP.md) (what is planned) · [docs/DEMO.md](docs/DEMO.md) (try it on a throwaway cluster) · [docs/PRODUCTION.md](docs/PRODUCTION.md) (before team use) · [docs/SUPPORT.md](docs/SUPPORT.md) (help and releases) · [CHANGELOG.md](CHANGELOG.md) · [docs/guide/](docs/guide/README.md) (how it works and why, chapter by chapter)

<details>
<summary>For contributors: develop, and project layout</summary>

```bash
make ci           # the full check, same as GitHub; free, needs no key
make hooks        # secret scan before every commit, make ci before every git push
make check-model  # can my key use this model?
make eval-live    # re-run the attack tests on the current model (costs money)
```

The Go code is built and tested on Linux, macOS and Windows on every change. The shell tooling (`Makefile`, `scripts/*.sh`) needs Linux, macOS or WSL (Windows Subsystem for Linux), so develop there. Releases are described in [docs/RELEASING.md](docs/RELEASING.md).

```
cmd/analyzer      the program
cmd/eval          attack tests against recorded or live AI answers
internal/agent    producer, fetcher, analyzer, git agent, and the service that runs one investigation at a time
internal/report   builds the report from the answer and checks the quoted evidence
internal/serve    the REST API (log-analyzer serve)
internal/toolbox  the 10 read-only tools, validation, policy
internal/redact   secret masking
internal/llm      model clients (Gemini, OpenAI-compatible, Anthropic), recorder, cost limits
internal/protocol messages between agents
internal/ttlmap   map whose idle entries expire
internal/rootcause pulls the category and the summary out of the AI's answer
internal/creds    finds the API key (a file, or the environment)
internal/notify   posts finished investigations to chat
internal/rating   keeps the Right, Partly and Wrong marks and builds the scorecard
internal/reportout saves the report as a markdown file
accuracy/         labelled test apps and the published scorecard
scripts/          the shell and Python tooling behind make
evals/            attack cases and results
deploy/helm       Helm chart
docs/             INSTALL, DEMO, MODELS, OUTPUT, CLUSTER, HELM, PRODUCTION, ACCURACY, API, CHATOPS, RATINGS, CONFIG, DATA-FLOW, SECURITY, SUPPORT, LIMITS, ROADMAP, RELEASING, guide/
testdata/         sample logs
incidents/        reports written by early runs
```
</details>

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE). To report a security problem, see [SECURITY.md](SECURITY.md). To contribute, see [CONTRIBUTING.md](CONTRIBUTING.md).

Also tried: [Laya, a small local classifier as a second opinion: what happened and why](docs/LAYA.md).

### How the offline heuristics interpret critical evidence

Log files and Kubernetes heuristics share memory and runtime failure detection.
File analysis also checks disk failures and restart loops. A restart count,
signal or exit code 137 alone establishes neither memory exhaustion nor a
restart loop. The Kubernetes heuristic needs separate evidence for a cause.

Each match uses up to 128 bytes on either side within a clause. The parser
checks up to six preceding words for negation or uncertainty and up to ten
counter fields for a reading. For example, `OOMKilled observed=false` and
`panic events in last 5 minutes: 0` are negative. An incomplete window or
unknown reading is inconclusive. Only affirmative matches contribute, so
`ENOSPC=0; write: no space left on device` still reports a disk failure.

Supported Kubernetes forms include pod rows, explicit termination reasons
and single-line JSON DiskPressure conditions with status "True" in the same
object (standalone, under conditions or under status.conditions). The parser
doesn't join multiline conditions or infer whether an old event is current.
Bare status names, quoted examples, unusual panic payloads, and negation
outside the local context can still be misread. Separate independent
observations with semicolons or newlines when possible.
