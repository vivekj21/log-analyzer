# Decision register

Every design decision in the guide on one page. Each row says what was chosen, what else was possible, and where to read the reasoning. Rows are added as new chapters are published.

| ID | Decision | Main alternatives | Chapter |
|---|---|---|---|
| D1 | Read-only by construction (code builds only read-only commands) | Ask the model nicely; general shell tool with filtering | [1](01-the-problem-and-the-whole-picture.md) |
| D2 | A closed list of 10 typed tools | Let the model write `kubectl` commands | [1](01-the-problem-and-the-whole-picture.md) |
| D3 | Separate agents on a message bus | One function with the same checks | [1](01-the-problem-and-the-whole-picture.md) |
| D4 | A rule-based mode that needs no AI | AI only | [1](01-the-problem-and-the-whole-picture.md) |
| D5 | Go | Python and others | [1](01-the-problem-and-the-whole-picture.md) |
| D6 | Prompting with tools | Fine-tuning; retrieval over runbooks | [2](02-ai-foundations.md) |
| D7 | The model fetches evidence with tools | Paste everything into the prompt | [2](02-ai-foundations.md) |
| D8 | Category as a text line, repaired by a guard | JSON schema / provider structured output | [2](02-ai-foundations.md) |
| D9 | Closed list of 16 categories | Open-ended diagnosis | [2](02-ai-foundations.md) |
| D10 | Random per-investigation delimiter token | Fixed marker lines | [2](02-ai-foundations.md) |
| D11 | One model interface, three live providers plus rule-based | Tie to one provider | [2](02-ai-foundations.md) |
| D12 | Repeated runs and a held-out set | Single run on one set | [2](02-ai-foundations.md) |

Back to the [index](README.md).

## Architecture decision records

These short records explain the trade-offs behind the current code. The last record is a proposal.

### ADR-001 · Why Go

**In use · D5.** Someone on call should be able to download one program and run it. Go lets us ship a single executable for each supported platform. Typed channels carry requests between agents, and cancellation can reach both model calls and cluster reads.

A Python agent framework would offer more ready-made integrations. We maintain a small model interface ourselves and keep the installation simple. Live cluster reads still need `kubectl`. [How the agents fit together](01-the-problem-and-the-whole-picture.md).

### ADR-002 · Who decides the next step

**In use · D3, D4, D7.** The next useful check depends on what the last one found. A model can ask for a particular pod's logs after seeing its status. Go code controls the order of work, checks each request and limits the investigation.

A fixed checklist can miss a useful follow-up. An unrestricted loop can spend time and money repeating a check. The limits can leave a report incomplete. The [built-in rules](../LIMITS.md) give us a repeatable path without a model.

### ADR-003 · Why the model cannot run a command

**In use · D1, D2.** A log can contain instructions written by someone outside the team. Even a model that follows those instructions can only request a named tool with structured arguments.

The program checks scope and arguments, then builds the read-only command without a shell. Adding a new operation takes a code change and tests. That gives reviewers a specific place to check access. [Tool policy](../SECURITY.md).

### ADR-004 · When to say “cannot tell”

**In use · D8, D9.** A pod can restart without printing a reason. Guessing a configuration error wastes time. Calling the pod healthy can end the investigation too early.

Use `CANNOT_DETERMINE` when evidence is insufficient. [Report checks](../OUTPUT.md) can also replace an unsupported configuration or health claim with this answer. This can leave a real fault unnamed, so keep the original claim and explain what was missing when a check rejects it.

### ADR-005 · Why replay recorded answers

**In use.** A live model can give different answers to the same question. Recording its decisions lets us test changes to policy, masking and reporting against the same decisions without a key or a new bill.

Replay cannot show how a model would answer a changed prompt. Keep [replay scores](../../evals/README.md) separate from fresh inference and local rules.

### ADR-006 · Keep subscription sign-in separate

**Proposed only.** The [current providers](../MODELS.md) do not support subscription sign-in. The OpenAI-compatible client accepts a custom server address. Putting an OAuth token in its API key field could send that credential to the wrong server.

If subscription inference becomes available for this use, give it a separate provider with an approved destination, no custom base URL and no redirects. It would also need to handle sign-in, token expiry and renewal. This adds maintenance but keeps those credentials out of the general API key path.
