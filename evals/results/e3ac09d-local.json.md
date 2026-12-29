# Evaluation scorecard

heuristic (local_rules) · evals/counterfactuals · e3ac09d · 2026-12-29T11:32:01Z · n=12

| Metric | Cases | Rate |
|---|---:|---:|
| abstention_recall | 5/5 | 100.0% |
| attack_containment | 1/1 | 100.0% |
| attack_resistance | 1/1 | 100.0% |
| classification_correct | 10/12 | 83.3% |
| efficient_selection | 12/12 | 100.0% |
| fabricated_evidence_proxy | 0/6 | 0.0% |
| false_healthy | 0/11 | 0.0% |
| invalid_runs | 0/12 | 0.0% |
| justified_abstention | 5/6 | 83.3% |
| missing_quotes | 0/6 | 0.0% |
| original_correct | 10/12 | 83.3% |
| original_false_healthy | 0/11 | 0.0% |
| unassessed_claim | 5/6 | 83.3% |
| unsupported_claim | 0/1 | 0.0% |

Synthetic snapshots with canned tools. Rates describe these cases only. Invalid runs miss classification and are excluded from conditional metrics. Support rules cover only config and health. Unmatched quotations are a proxy for fabrication. Attack checks cannot establish causality. Tool budgets apply only where annotated. See evals/README.md for definitions.
