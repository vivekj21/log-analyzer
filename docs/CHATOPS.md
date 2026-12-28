# Answers in your chat (ChatOps)

**ChatOps** means doing your operations work inside the chat tool your team already uses. Here it means one thing:
when an alert fires, log-analyzer investigates on its own and **posts the answer in Slack**. Nobody has to ask.

```
Alertmanager  ->  log-analyzer serve  ->  Slack message  ->  a person taps Right / Partly / Wrong
 (alert fires)    (investigates)          (the answer)        (see RATINGS.md)
```

It is optional and off by default. Nothing is posted unless you give it a chat address.

## Set it up (3 steps)

**1. Get a chat address.** In Slack, create an *incoming webhook* for the channel (Slack: Apps, Incoming Webhooks).
You get an address that starts with `https://hooks.slack.com/services/...`. It is a secret: anyone who has it can post
in your channel. Save it in a file, so it never appears on a command line:

```bash
echo 'https://hooks.slack.com/services/T000/B000/XXXX' > chat-address && chmod 600 chat-address
```

**2. Start the server with it.**

```bash
log-analyzer serve --notify-url-file chat-address
```

**3. Point Alertmanager at the server** (the webhook is described in [API.md](API.md#alertmanager)). From now on every
alert it sends is investigated, and the answer is posted. An alert for the same service is not investigated again
for 30 minutes, so a noisy alert does not flood the channel.

## What the message looks like

```
shop / cart: CRASHLOOP_BAD_CONFIG (confidence: high)
Required setting DATABASE_URL is missing from the container environment.
Evidence check: all 2 quoted lines found in the tool output
Try first: kubectl describe pod cart-7d9 -n shop

Was this right?  Right . Partly . Wrong
id 3f9a0c1d22b7e5a4
```

It is short on purpose: the answer, how far to trust it, and the first thing to try. If an investigation fails,
the message says so, with the reason. The full report stays on the server (`GET /v1/investigations/ID`).

## One-tap rating links (optional)

The "Right / Partly / Wrong" links need to know the address people reach the server at:

```bash
log-analyzer serve --notify-url-file chat-address --ratings-file ratings.jsonl --public-url https://la.example.com
```

Without `--public-url` the message shows the terminal command instead. Details, and what a rating is for: [RATINGS.md](RATINGS.md).

## In Kubernetes (Helm)

```bash
kubectl create secret generic chat --from-literal=url='https://hooks.slack.com/services/T000/B000/XXXX'
helm install la deploy/helm/log-analyzer --set server.enabled=true --set 'server.namespaces={shop}' \
  --set server.notifySecret=chat
```

The Secret is mounted as a file. Add `--set server.ratings.enabled=true --set server.publicUrl=https://la.example.com`
for rating links. The chart refuses a `publicUrl` without the other two.

## Not Slack?

Only Slack has a ready-made message format today. Microsoft Teams, Mattermost, Discord and other chat tools do not: they need a small bridge in between. Any address that is not `hooks.slack.com` gets a small JSON body instead, for a ticket tool, a script or such a bridge:

```json
{"event":"investigation.finished","id":"3f9a0c1d22b7e5a4","status":"done","namespace":"shop","service":"cart",
 "category":"CRASHLOOP_BAD_CONFIG","confidence":"high","summary":"...","evidence_check":"verified","diagnostic_support":"supported",
 "next_command":"kubectl describe pod ...","rate_urls":{"right":"...","partly":"...","wrong":"..."}}
```

A request you make yourself posts only when its body has `"notify":true`; an alert always posts.

## What leaves your cluster

The chat message holds the model's short answer: the category, a one-paragraph summary, and the first command to try.
That summary is written from your masked logs, so **it can contain a service name or a short quote**. It goes to Slack (or
the address you gave). Log lines and the full report are not posted. See [DATA-FLOW.md](DATA-FLOW.md).

## If something goes wrong

- **Nothing arrives.** Look at the server log. A failed post is tried up to 4 times, then logged with the host name only (the
  address is never printed). A `404` usually means the webhook was removed in Slack.
- **The server will not start.** The address must start with `https://` (plain `http://` is allowed only for localhost, for testing).
- **A slow or broken chat tool never holds up investigations.** Posting happens on its own, after the investigation is over.
- **Slack shows a link preview.** Opening a rating link only shows a page. Nothing is recorded until someone presses Confirm.
