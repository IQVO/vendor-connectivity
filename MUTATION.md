# Mutation testing (gremlins)

> Settings: `.gremlins.yaml` (gremlins v0.6.0, one worker, timeout coefficient 30, thresholds
> `efficacy: 99` and `mutant-coverage: 99` as plain numbers: a quoted value is read as 0 and never
> gates). Run: `make mutation` (gremlins per package of `MUTATION_FAST_PKGS`, stops at the first package
> below a threshold), `make mutation-full` (all of `./internal/domain` in one run).

## What runs where

| Gate | Packages | When |
|---|---|---|
| CI `mutation-fast` = `make mutation` under `ulimit -v 4000000`, timeout 30 min | every package under `internal/domain` (`MUTATION_FAST_PKGS := $(wildcard ./internal/domain/*/)`): the four class-A aggregates `purchaseorder`, `vendor`, `submission`, `returns` and the class B/C packages `inbound`, `network`, `shared` (classes: PBT.md "Model-based coverage") | every push and PR (blocking) |
| CI `mutation` | `./internal/domain` in one run | weekly schedule / manual |
| CI `drift` coverage-quality step | `./internal/domain` (advisory) | schedule |

The Makefile list is the single source of truth: the CI job calls `make mutation` instead of keeping its
own loop, and a new domain package is gated automatically. `shared/gs1` is not mutated here (the
wildcard does not descend into it): it is byte-identical to the harness template and tested there.

## Measurement (wave 2, model-based tests)

Measured locally per package with the repo's `.gremlins.yaml`, a private `GOCACHE` and `go clean -testcache`
first; "before" on a copy of `origin/develop` (9cd1320), "after" on this branch. macOS cannot apply
`ulimit -v`, so the local loop ran with an RSS watchdog (kill any `*.test` above 2 GB) as the stand-in;
it never fired.

| Package | Class | Before: killed / lived / not covered | Before: efficacy / coverage | After: killed / lived / not covered | After: efficacy / coverage |
|---|---|---|---|---|---|
| `inbound` | C+B+D | 99 / 0 / 0 | 100.00 / 100.00 | 99 / 0 / 0 | 100.00 / 100.00 |
| `network` | C | 17 / 0 / 0 | 100.00 / 100.00 | 17 / 0 / 0 | 100.00 / 100.00 |
| `purchaseorder` | A | 122 / 0 / 0 | 100.00 / 100.00 | 122 / 0 / 0 | 100.00 / 100.00 |
| `returns` | A | 37 / 0 / 0 | 100.00 / 100.00 | 37 / 0 / 0 | 100.00 / 100.00 |
| `shared` | B | 187 / 0 / 0 | 100.00 / 100.00 | 187 / 0 / 0 | 100.00 / 100.00 |
| `submission` | A | 47 / 0 / 0 | 100.00 / 100.00 | 47 / 0 / 0 | 100.00 / 100.00 |
| `vendor` | A | 22 / 0 / 0 | 100.00 / 100.00 | 22 / 0 / 0 | 100.00 / 100.00 |

Every package passes the thresholds before and after, so no package is left out of the PR loop and no
threshold changed. gremlins' score did not move because the example tests already killed every mutant
gremlins generates; the wave-2 model tests add what gremlins cannot generate (event fields, refused
commands leaving the whole snapshot unchanged, redelivery and replay order, the use-case idempotency
paths): 25 hand mutants of exactly those guards are killed by the new properties (PBT.md "Model-based
coverage").

The model tests run inside gremlins' test command (no build tags), and their coverage twins pass at
rapid's default 100 checks 300 runs in a row, so they never make gremlins' coverage pass flaky.

## Equivalent mutants

None among gremlins' mutants (every package at 100%). One hand-mutation candidate was equivalent and is
recorded in PBT.md: `IssueOnRelease`'s `err == nil` branch of `FindByRelease` is redundant with the
`else if !errors.Is(err, ports.ErrNotFound)` branch for a nil error.
