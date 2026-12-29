# Security policy

## Report a problem

Please report security problems **privately**. Use the **Security** tab of this repository and choose **Report a vulnerability**.
Do not open a public issue with exploit details, and do not paste real secrets anywhere.

This is a personal open-source project. There is no guaranteed response time, but every report is read.

## What counts as a security problem

- A secret or personal data that reaches the model service, a report or a log although it should have been masked.
- A way to make the tools do more than read: another namespace, a write action, a command the fixed tool list does not allow.
- Text in a log or a Kubernetes object that makes the AI ignore its rules and gets past the policy checks.
- A way to read credentials, such as the model key, through the tools or the reports.

## Outbound requests

A network observer can read plaintext tokens and logs. A redirect can replay a
diagnostic POST to another service, even on the same host. Configure the final
REST, model and webhook URLs directly. These clients refuse redirects, including
HTTPS downgrades, even when plaintext is enabled.

HTTP works for loopback IPs and literal `localhost`. REST normalizes its case
for Go's proxy bypass. Webhooks no longer accept HTTP for `*.localhost` aliases,
which may go through a proxy. Use HTTPS for remote webhooks.

Remote HTTP requires separate consent for REST (`--allow-server-http`) and
models (`--allow-http` or `LLM_ALLOW_HTTP=true`). This now includes Gemini SDK
endpoint overrides such as `GOOGLE_GEMINI_BASE_URL`. Direct Gemini callers
without a consent option, including the evaluator, require HTTPS off loopback.
Only configure endpoints and proxies you trust with request contents.

## Supported versions

The latest release and `main` are supported. Older releases do not get fixes. See [docs/SUPPORT.md](docs/SUPPORT.md).

## How the project protects itself

The layers, what each one stops, and what is still not covered are described in [docs/SECURITY.md](docs/SECURITY.md).
Where data goes is described in [docs/DATA-FLOW.md](docs/DATA-FLOW.md).
