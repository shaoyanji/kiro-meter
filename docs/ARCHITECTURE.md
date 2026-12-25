# Architecture

Standard library only. Single `main` package.

| File | Role |
| --- | --- |
| `client.go` | Token resolution (env or file), `GET /healthz`, JSON-RPC `tools/call` for `kiro_list` and `kiro_result`. Read-only. |
| `metrics.go` | Pure logic: status counts, median, failure rate, per-day buckets (UTC `created_at`), window filter, budget. |
| `bagua.go` | Trigram table, tag and JSON annotation, oracle byte, posture selection. |
| `report.go` | `BuildReport`, text and HTML rendering (`html/template`, no scripts), `explain`. |
| `main.go` | CLI: `report`, `jobs`, `result`, `explain`, `version`. |

Flow: `report` resolves the token, calls healthz, then `kiro_list`, filters by
`--since`/`--until`, aggregates, computes the budget, and selects a Bagua posture.
Gateway failures still yield a `kan` report and exit code 1.

Posture precedence: `gen` (cap exceeded) > `kan` (unreachable, auth failure,
healthz not ok) > `xun` (failure_rate >= 0.2) > `li`. The JSON `byte` follows
`code + evidence_rank*8 + parity*64 + holds*128`; only `li` sets parity and holds.

Tests use `httptest` as a mock gateway.
