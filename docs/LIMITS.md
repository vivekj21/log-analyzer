# Known limits

Log Analyzer is an early release. This page lists what you should know before relying on it. The short version is in the README, under "Good to know".

## How much to trust a report
- **The AI can be wrong.** A person should review every report before acting on it. The scorecard in [accuracy/RESULTS.md](../accuracy/RESULTS.md) shows where it is right and where it is not.
- **The safety tests are small.** There are 8 hand-written prompt-injection cases, run on one model and one run. The model resisted them even without the code guards, so the guards are insurance, proven by deterministic tests.
- **Only Gemini has been attack-tested, and only on 8 attacks.** The OpenAI-compatible and Anthropic providers have not been run against them. A larger set of 41 attacks is written (`evals/attack-cases`) and the code defences are proven against all of them by free tests, but the run against a real model has not been done yet.

- **A long log is read in parts.** Nothing is cut off, but each part is read on its own and a last request combines the notes. A cause that needs lines from two different parts at once is seen only through the notes, and this has not been measured on real models yet.

## Your data
- **Masking is pattern-based.** It covers secrets and email addresses. Unknown secret formats and other personal data can slip through. You can add your own rules for them (`--mask-file`); see [DATA-FLOW.md](DATA-FLOW.md).
- **In live mode, logs are sent to the model service you chose** and leave your environment, unless it runs on your own machine. Free tiers of some services may be read or used for training. Read [DATA-FLOW.md](DATA-FLOW.md) before using real data.
- **Reports are stored outside the repository** and are not backed up unless you push that folder.

## Your cluster
- **Data in the same namespace stays readable.** Run it with a read-only Kubernetes account (the Helm chart sets this up for you).
- **It suggests fixes and never applies them.** This is by design.
- **Not yet run on a production cluster.** The Helm chart and the Docker image passed tests on a local k3d cluster, with the rule-based model and with live Gemini.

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

- **The evidence check proves a quoted line exists, not that it supports the answer.** One rule closes the worst case (a "bad configuration" answer needs a quote from the application's own output). Other causes have no such rule yet. See `docs/ACCURACY.md`.
