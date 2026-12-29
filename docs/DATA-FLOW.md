# Where your data goes

Short version: **in the default mode nothing leaves your cluster. In live mode, log text is sent to the model service you chose (Gemini, an OpenAI-compatible service, or Anthropic).**

## Pick a mode

| Mode | Where the data goes | Accuracy |
|---|---|---|
| Rule-based (`--llm heuristic`, the Helm default) | Nowhere, even if a key is present. Everything stays on the machine or in the cluster. | Lower than live. See the scorecard; it varies between runs. When unsure it says "cannot tell". |
| Live (`--llm live`) | Masked log text goes to the model service you chose. If that is a server on your own machine (for example Ollama), it stays there. | See the scorecard for each model service. |

The scorecard is in [accuracy/RESULTS.md](../accuracy/RESULTS.md). It is a small test, so read its limits before trusting the numbers.
The safe default is less accurate on purpose. You switch to live mode yourself, knowing what leaves.

## What is sent to the model service in live mode
- **Cluster investigation:** the masked symptom (from the command line, REST API or Alertmanager) and the masked output of the read-only kubectl tools the AI asks for (for example pod lists, events, pod logs, deployment specs). Names of namespaces, pods and services appear in that text.
- **Log-file mode:** if a model API key is set, the whole file, masked. A file longer than one part (50,000 characters, `--log-chunk-chars`) is read in parts: each part is its own request for notes, and a last request sends the notes (written by the model from your log) to be combined. Nothing is cut off. At most 8 parts are read (`--log-max-parts`); a longer file is not sent at all, you are told, and you can raise the limit. With no key, or with `--llm heuristic`, nothing is sent.
- The AI's answers come back and are used to write the report.

## What each model service receives
The same content goes to whichever service you choose. Only the address and the sign-in differ.

| Service | Where the request goes | How the key is sent |
|---|---|---|
| Gemini (`--provider=gemini`, the default) | Google's Gemini API | Google's client library, with your key |
| OpenAI-compatible (`--provider=openai`) | The `--base-url` you set (OpenAI, Groq, OpenRouter, Mistral, or a server on your own machine) | `Authorization: Bearer` header |
| Anthropic (`--provider=anthropic`) | Anthropic's API or your configured base URL | `x-api-key` header |

Use the final HTTPS address. Model clients refuse redirects. For a local server, HTTP works with `localhost` or a loopback IP. The [model and REST client settings](CONFIG.md) for remote HTTP are separate.

In cluster mode the request includes the fixed instructions of the tool, the names and parameter descriptions of the read-only tools, your masked symptom text (cut to one line of at most 500 characters), and the masked log text or tool output. Log text and tool output are marked as untrusted data. Earlier tool output in the same investigation is sent again with each new request.

In file mode the model receives masked log text or notes from earlier parts. The program uses the API key for authentication and does not add your kubeconfig or Kubernetes credentials to the prompt.
The service sees the model name and the request. Each service has its own rules on keeping and using it; see "Free tiers versus paid" below.

## What is masked first
The same rules apply to symptoms, alert text, tool output and log files. The analyzer replaces these matches with `[REDACTED]` —
passwords, tokens, API keys and similar `name=value` pairs (also in JSON, and as environment `name:`/`value:` pairs in YAML), passwords inside URLs (`scheme://user:password@host`), `Authorization` headers, AWS keys, GitHub, Google API, Stripe, Slack and `sk-` keys, JSON Web Tokens, private-key blocks, Kubernetes Secret values, and **email addresses**.

## Your own masking rules
The built-in masking does not know your customer names, order numbers or phone formats. You can add rules for them. Give a file with `--mask-file` (for `serve` too; the environment variable `LOG_ANALYZER_MASK_FILE` does the same):

```
# one rule per line; empty lines and lines starting with # are skipped
text: Acme Payments Ltd
regex: \bCUST-[0-9]{6}\b
```

- `text:` finds the words anywhere, in upper or lower case. It is not a pattern, so dots and plus signs mean themselves. It needs at least 3 characters.
- `regex:` is a [Go regular expression](https://pkg.go.dev/regexp/syntax).
- Whatever a rule finds becomes `[REDACTED]`, before the text is sent, shown or saved.

A rule file cannot do anything nasty, by design:
- **It can only add masking.** The built-in masking always runs, first, and cannot be turned off.
- **It can only write `[REDACTED]`.** There is no replacement text, so a rule cannot add words to a log or copy a part of it.
- **It cannot freeze the program.** Go regular expressions never backtrack. The file is at most 64 KB, with at most 50 rules of at most 200 bytes.
- **A rule that matches nothing at all is refused** (for example `regex: a*`), and if rules make the text much longer, the whole text is hidden instead (it fails towards hiding more).
- **A bad file stops the program** with the line number and the problem. It never runs without the masking you asked for, and the message never repeats your rule, because the rule can itself be sensitive.
- **Only the person who starts the program sets rules.** Nothing sent to the REST API can add, change or remove a rule.

Only the number of rules is printed at start. You still need to check the result: a rule you forgot to write masks nothing.

## Symptoms and alerts

The analyzer checks each field before it shortens the text. It checks again if putting the text on one line changes it.

- **Command line and REST API.** The symptom is kept on one line, up to 500 characters.
- **Alertmanager.** The analyzer combines the alert name (up to 80 characters) with up to 300 characters from `summary`. If that is empty, it tries `description`, then `message`. Logs and webhook replies use the masked name. To spot repeat alerts, the server keeps a hash in memory. It uses the name before masking, with spacing cleaned up and a limit of 80 characters.

The investigation starts with the masked symptom. The same text is used in model requests, reports (even if the investigation stops early) and optional Git records.

### When you use `--server`

The client masks the symptom before sending it. The server then applies its own rules. To mask tool output, install your rules on the server.

The client normally keeps line breaks so the server can check the original layout. If putting the text on one line reveals another match, the client sends the masked line. For multiline input in that case, it sends only `[REDACTED]`. Install rules that depend on spacing or line breaks on the client too.

Keep secrets out of command arguments. Shell history and process listings can show them before the analyzer starts. Use HTTPS for REST and webhook requests and keep request bodies out of proxy logs. Server rules only apply after the request arrives.

## What is NOT masked
Masking can miss anything outside the patterns. For example, a value that is hidden in `password=example` may still be visible if you paste the value on its own. Unless you add a matching rule, the following can also remain visible.
- Names, phone numbers, IP addresses, customer or order IDs, a secret written inside a sentence (for example "the password is ..."), and any secret in a format the patterns do not know.
- Free text in your logs that does not look like a secret or an email.

If your logs can contain personal data of that kind, use the rule-based mode or do not send them.

## What is stored
By default the report is only shown on the screen and nothing is stored. The note printed at the end of each run tells you what was saved and whether any log text was sent to a model service. With `--output` it is also saved as a file (the same text as on the screen). With `--save-tool-output DIR` the masked text that a cluster investigation collected with `kubectl` is also saved, one file per tool call, in a folder only you can read. It is what the analysis worked from, so treat it as sensitive: masking is not perfect. With `--git` or `--git-repo` it is also committed to a Git repo. A Git commit holds the symptom, the AI's conclusion, and up to 10,000 characters of masked evidence. In the Helm chart the Job commits to `/data/incidents`, which is lost when the pod is deleted unless `storage.persistence=true`; the report is also in the pod log. Record mode (used for tests) also saves the model conversation to local files; treat those as sensitive.

## What goes to chat, and what the ratings file holds
Chat is off unless you give `--notify-url-file`. When it is on, each finished alert investigation posts a short message to that address: the category, the confidence, the model's one-paragraph summary and the first command to try. The summary is written from your masked logs, so it can mention a service name or quote a short line. Log lines and the full report are not posted. The address is a secret: it is read from a file, never printed, and left out of error messages.
The ratings file (`--ratings-file`) holds one line per rating: time, report id, category, confidence, evidence-check result, model name, program version, the rating and an optional note of at most 300 characters. It holds no log text, no report text and no namespace or service names.

## What never leaves
The API key is read from a file (best) or an environment variable and used only to sign in to the API. It is never logged, and the `kubectl` processes the tool starts do not receive it. In the Helm chart it is mounted as a read-only file, not an environment variable. Cluster access uses the pod's Kubernetes service account, with read-only permissions, and those credentials are not part of what is sent.

## Free tiers versus paid
Each model service has its own rules on who may read your data and whether it is used for training. This changes often, so read the current terms of the service you pick before sending real logs.
What I found: Google's Gemini API terms treat free and paid use differently. In the version I checked, unpaid use lets human reviewers read inputs and outputs to improve Google's products and tells you not to submit sensitive, confidential or personal information; paid use (a project with billing enabled) says they are not used to improve products. A comparison page dated 18 October 2026 (a third party, not the providers) listed Groq and Cloudflare Workers AI as free tiers that state they do not train on API data, and Gemini (outside the EU, UK and Switzerland) and Mistral as free tiers that may.
So: free tiers are fine for demos and fake data. For real logs use a paid account whose terms you have read, or a model server you run yourself.

## Helm chart safeguard
The chart defaults to `llm.mode=heuristic`. The same switch covers every provider. `llm.mode=live` refuses to install until you also pass `--set llm.acknowledgeDataLeavesCluster=true`. `make ci` checks this.

---
*This page describes how the code behaves. It is not legal advice. Check your own privacy and legal requirements and Google's current terms before sending real data to any external service.*
