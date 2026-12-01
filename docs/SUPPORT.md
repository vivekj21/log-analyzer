# Support and releases

Back to the [README](../README.md).

Log Analyzer is a personal open-source project. This page says what you can expect.

## Ask for help or report a problem

- **A wrong or unhelpful diagnosis:** open an issue and choose **Wrong or unhelpful diagnosis**. It asks for what the report said and what was really wrong. These reports are the most useful thing you can send.
- **A bug, a question or an idea:** open a normal issue.
- **A security problem:** report it privately. See [SECURITY.md](../SECURITY.md). Do not open a public issue.

Do not paste secrets or personal data in an issue. Masking catches common patterns, not everything. See [DATA-FLOW.md](DATA-FLOW.md).

## What to expect

There is no guaranteed response time. Every issue is read. Wrong-diagnosis reports are used to decide what to improve next.
There is no paid support.

## Human review

The AI can be wrong, and so can the built-in rules. A report is a suggestion with evidence. Read the evidence, check it against your cluster, and decide yourself. The tool only reads and never changes your cluster.

## Which versions are supported

The latest release and `main`. Older releases do not get fixes. If you hit a problem on an older release, update first.

## How releases work

- **Version numbers** look like `0.MINOR.PATCH`. While the first number is 0, the project is early: a new minor version (0.2, 0.3) can change flags, settings or the report. A patch version (0.2.1) is for fixes only.
- **When a release is made:** when `main` has changes worth shipping and all checks (CI and the end-to-end run) are green.
- **What changed** is written for every release in [CHANGELOG.md](../CHANGELOG.md). Changes that can affect you are listed first.
- **What a release contains,** and how to check that a download is genuine, is in the README ("Verify a download") and in [RELEASING.md](RELEASING.md). Releases are built and signed by GitHub, not on a laptop.
- **Version 1.0** will be called only after real teams have used it and the settings have stopped changing.

---
*This page states intentions for a personal project. It is not a service-level agreement.*
