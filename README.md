# kiro-meter


**Meter Kiro cloud builds through the kiro-mcp gateway.**

[![Go](https://img.shields.io/badge/Go-1.23+-00ADD8?logo=go)](https://go.dev/)
[![CI](https://github.com/shaoyanji/kiro-meter/actions/workflows/ci.yml/badge.svg)](https://github.com/shaoyanji/kiro-meter/actions/workflows/ci.yml)
[![Pages](https://github.com/shaoyanji/kiro-meter/actions/workflows/pages.yml/badge.svg)](https://github.com/shaoyanji/kiro-meter/actions/workflows/pages.yml)
[![demo](https://img.shields.io/badge/demo-GitHub%20Pages-58a6ff)](https://shaoyanji.github.io/kiro-meter/)
[![spec](https://img.shields.io/badge/spec-SPEC.md-blue)](SPEC.md)

Meter and budget tracker for kiro-mcp jobs, sessions and output volume

## Quick start

```bash
go test ./...
```

See [`docs/`](docs/) for endpoints and architecture, [`SPEC.md`](SPEC.md) for the
reviewed build spec, and the [live demo](https://shaoyanji.github.io/kiro-meter/).

## Bagua epistemics

Every record/report this project emits can carry the canonical tag
`[bagua:<trigram>:<bits>:<code>:<meaning>:<act>]` and JSON `bagua` object.
The oracle byte follows nixconfig `flake/bagua.nix`:
`byte = code + evidence_rank*8 + pareto_parity*64 + holds*128`.
See [`docs/TAGS.md`](docs/TAGS.md) or `bagua-grep legend` in the fleet.

| Glyph | Name | Bits | Meaning | Act |
| --- | --- | --- | --- | --- |
| ☰ | qian | 111 | full-triad-oracle | synthesize |
| ☱ | dui | 110 | structural-policy | validate |
| ☲ | li | 101 | evidenced-policy | ground |
| ☳ | zhen | 100 | policy-boundary | act |
| ☴ | xun | 011 | typed-claim | tension |
| ☵ | kan | 010 | ontology-only | uncertainty |
| ☶ | gen | 001 | epistemic-only | halt |
| ☷ | kun | 000 | ungrounded-prose | eof |

## License

MIT
