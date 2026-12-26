# ADR 0019: Fleet observability standard v2

## Status

Accepted (2026-12-25). Extends [ADR 0008](./0008-fleet-observability-standard.md);
where the two differ, this one holds.

## Context

ADR 0008 gave the three binaries telemetry setup, trace ids in logs, server
spans and consumer spans. Still missing: client spans and trace propagation on
the four neighbour calls, query spans and pool statistics, producer spans,
MCP tool spans, and `/readyz` exclusion from server spans. Two paths could copy
caller text into telemetry: the CloudEvents SDK quotes the whole payload in its
decode error, and the A2A span took the client's skill id and problem detail.

## Decision

1. One HTTP chain, `httpobs.UseObservability`, on REST, MCP and A2A:
   RequestID, otelchi, request duration, active requests, request log,
   Recoverer; `/healthz` and `/readyz` get none of the telemetry.
   `internal/adapters/inbound/requestlog` moved into `internal/adapters/httpobs`.
2. The neighbour clients are wrapped in `otelhttp`. A query string is set aside
   while the span records `url.full` and is dropped from client errors.
3. The pgx pool uses `otelpgx` (statement text, never parameter values) and
   records pool statistics.
4. The outbox relay and the dead-letter publish open one `<topic> publish`
   producer span per message and send its trace context. The relay span
   continues the context stored with the row; the dead-letter span is a child
   of the failed consume span, whose ids the retry log lines carry too.
5. One span per MCP `tools/call` and per A2A skill. Names come from a fixed set
   (anything else is `unknown`); no argument or error text is recorded.
6. A decode failure is described by `internal/adapters/decodeerr` (kind and
   place, never a value) in logs, span statuses, client errors and the
   `x-dlq-error` header.
7. A fitness test fails on a JSON log handler without trace ids or a pgxpool
   without a tracer.

## Consequences

- A vendor call can be followed through the database, the neighbour calls and
  the published events.
- `x-dlq-error` and the log `error` of an undecodable message no longer show the
  offending value; read it from the dead-lettered body.
- The background loops (submission processing, expiry, retention) still start
  no span of their own, so their log lines carry no trace id.
- The frontend is static files behind nginx: no browser telemetry.
