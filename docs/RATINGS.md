# Ratings and the scorecard

**What is this for?** The accuracy numbers in [accuracy/RESULTS.md](../accuracy/RESULTS.md) come from test cases we wrote.
They do not tell you how log-analyzer does on **your** incidents. Ratings do. A person who knows the system says whether
each report was right, and the scorecard adds the answers up.

**Ratings stay in your deployment.** They are written to a file you choose, and the scorecard is read from that file only. Nothing is sent to a central place, so one person's wrong rating can never become "the truth" for everyone. A scorecard describes your own setup (your model, your cluster), not the tool in general.

This is **human-in-the-loop** feedback: a person checks the machine's work. It is **not** reinforcement learning. Nothing
retrains the model. The ratings are a measuring stick, so you know what to trust and we know what to fix.

```
report  ->  a person says Right / Partly / Wrong  ->  one line in a file  ->  scorecard
```

## Turn it on

```bash
log-analyzer serve --ratings-file ratings.jsonl
```

## Three ways to rate (they all write the same line)

1. **One tap in Slack.** With [ChatOps](CHATOPS.md) and `--public-url`, each message has Right, Partly and Wrong links. A link
   opens a small page showing what is being rated. Press **Confirm** (you may add a note). Opening a link alone records nothing,
   because chat tools open links by themselves to make previews. The key in each link works for that one report only.
2. **A terminal command.** The id is the last line of the chat message:

   ```bash
   log-analyzer rate 3f9a0c1d22b7e5a4 wrong --note "it was the database, not the config" --server 127.0.0.1:8080
   ```

3. **The API,** for your own tools: `POST /v1/investigations/{id}/rating` with `{"rating":"right"}` (see [API.md](API.md)).

A report can be rated for **7 days** after it finishes. Changed your mind? Rate again: the latest rating counts. The list of
rateable reports is kept in memory, so a restart of the server closes the window for older reports.

## What is stored

One line per rating, in the file you chose (mode `0600` on Linux and macOS; Windows has no such mode, so keep the file in a folder only you can read):

```json
{"time":"2026-12-01T10:04:00Z","id":"3f9a0c1d22b7e5a4","category":"OOM_KILLED","confidence":"high","evidence_check":"verified","model":"gemini-2.5-flash","version":"0.9.0+abc1234","rating":"wrong","note":"it was the database"}
```

It holds **no log lines, no report text, no namespace or service names**. Only what is needed to measure the software. The note is
yours: it is cut at 300 characters, so do not paste logs into it. This makes the file safe to send to a colleague or to us.

## The scorecard

```bash
log-analyzer ratings ratings.jsonl
```

It needs no server and no cluster. This is what it prints (the numbers below are made up, to show the shape):

```
Scorecard: 24 reports rated
Model: gemini-2.5-flash

Overall   63% of reports were right (15 right, 4 partly right, 5 wrong)

By kind of problem (the software's answer)
  OOM_KILLED                    9 rated    89% right   (0 partly, 1 wrong)
  CRASHLOOP_BAD_CONFIG          7 rated    86% right   (1 partly, 0 wrong)
  NETWORK_TIMEOUT               5 rated    20% right   (2 partly, 2 wrong)
  DB_CONNECTION_FAILED          3 rated     0% right   (1 partly, 2 wrong)

Can you trust the confidence label?
  Reports that said "high confidence": 88% right (14 right, 1 partly right, 1 wrong)

Does the evidence check help?
  Every quoted line was found in the tool output: 88% right (16 reports)
  Not checked, or some lines missing:              13% right (8 reports)

"Right" counts only the reports rated right. Partly right is shown separately, never added to right.
A report rated twice counts once, with its latest rating.
```

How to read it:

- **Overall:** the share of reports rated Right. *Partly right* is never added to Right.
- **By kind of problem:** which answers to trust, and which to double-check.
- **Confidence label:** if "high confidence" reports are not clearly more often right than the rest, do not lean on the label.
- **Evidence check:** every quote in a report is checked against what the tools really returned. This row shows whether a clean
  check goes with a correct answer.
- **Under 20 ratings** the percentages are not reliable, and the scorecard says so.

## In Kubernetes (Helm)

```bash
helm upgrade --install la deploy/helm/log-analyzer --set server.enabled=true --set 'server.namespaces={shop}' \
  --set server.ratings.enabled=true
kubectl exec deploy/la -- log-analyzer ratings /ratings/ratings.jsonl
```

`server.ratings.enabled` creates a small disk (`100Mi`) so ratings survive a restart or an upgrade.

## Limits

- It measures what your people say. A person can be wrong, and a few ratings prove little.
- Reports and rating links live in memory: after a restart, links in old messages say they no longer work. Ratings already
  written are kept.
- There is no login on the rating page. Its only credential is the key in the link, so anyone who can see the Slack message can rate.
  Put TLS in front of the service ([API.md](API.md)).
