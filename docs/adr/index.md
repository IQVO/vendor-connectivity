---
id: index
title: Architecture decision records
sidebar_label: ADR index
slug: /
sidebar_position: 0
---

# Architecture decision records

The decisions of `vendor-connectivity`, in the order they were taken. The ADR bodies
are immutable; a changed decision gets a new ADR that supersedes the old one.
The *Status* column is copied from each ADR's own `## Status` section.

| ADR | Title | Status |
| --- | --- | --- |
| [0001](./0001-vendor-connectivity-bounded-context.md) | Vendor Connectivity is a bounded context of the retail network | Accepted (bootstrap) |
| [0002](./0002-aggregates-and-invariants.md) | the VendorAccount, PurchaseOrder and Submission aggregates, their invariants and the assumptions the model left open | Accepted (2026-10-23) |
| [0003](./0003-consumed-contracts-and-local-read-models.md) | consumed contracts, local read models, synchronous calls and relationships | Accepted (2026-10-23) |
| [0004](./0004-cloudevents-envelope-and-type-catalogue.md) | CloudEvents envelope and type catalogue | Accepted (2026-10-23) |
| [0005](./0005-inbound-shipments-receipts-and-catalog-packaging.md) | inbound shipments, inbound receipts and catalogue packaging | Accepted (2026-10-24) |
| [0006](./0006-mcp-server-adoption.md) | a read-only MCP server | Accepted (2026-10-24) |
| [0007](./0007-console-remote.md) | a warehouse-console remote (web MFE) | Accepted (2026-10-24) |
| [0008](./0008-fleet-observability-standard.md) | Adopt the fleet observability standard (logs, metrics, traces) | Accepted (2026-10-26) |
| [0009](./0009-a2a-inbound-adapter.md) | A2A inbound adapter (a read-only third driving adapter) | Accepted (2026-10-30) |
| [0010](./0010-adopt-the-fleet-rest-api-guideline.md) | Adopt the fleet REST API guideline | Accepted (2026-11-01) |
| [0011](./0011-agent-authority-levels-and-complete-mcp-surface.md) | agent authority levels and complete MCP surface | Accepted (2026-11-02) |
| [0012](./0012-purchase-order-lines-name-the-stock-owner.md) | Purchase-order lines name the stock owner | Accepted (2026-11-08) |
| [0013](./0013-cancel-the-purchase-order-when-a-release-is-withdrawn.md) | Cancel the purchase order when a release is withdrawn | Accepted (2026-11-10) |
| [0014](./0014-return-advices-and-outcomes.md) | return advices and return outcomes | Accepted (2026-11-14). Status note: its "inert consumer (empty topic, empty assignment)" before customer-returns exists no longer holds; consumers wait for their topic ([ADR 0018](./0018-consumers-wait-for-their-topics-before-joining.md)) |
| [0015](./0015-idempotency-replay-classes.md) | every problem type has a replay class; a retryable refusal is not stored under the Idempotency-Key | Accepted (2026-11-18) |
| [0016](./0016-retry-the-refusals-a-callee-releases.md) | retry the refusals a callee releases under its Idempotency-Key (consumer half of the replay-class rule) | Accepted (2026-11-19) |
| [0017](./0017-answer-a-cancel-request-for-a-released-purchase-order.md) | Answer a cancel request for a released purchase order | Accepted (2026-12-12) |
| [0018](./0018-consumers-wait-for-their-topics-before-joining.md) | Every Kafka consumer (all six, built by `newConsumer`) waits for its topic to exist before building its reader and joining its group (kafka-go joins inside `NewReader`; a topic missing then is never picked up): metadata poll, 250 ms to 5 s backoff, no upper bound, clean cancel, never creates a topic, `/readyz` unchanged; red-first integration test | Accepted (2026-12-13) |
| [0019](./0019-fleet-observability-standard-v2.md) | Fleet observability standard v2: client, database, producer and MCP spans; no payload or query text in telemetry | Accepted (2026-12-25) |
| [0020](./0020-onboard-the-vendor-from-an-approved-partner-application.md) | Onboard the vendor account from an approved partner application (partner-onboarding `PartnerApplicationApproved`, `APPLICATION_CONSUMER_GROUP`); partner ids starting with punctuation are dead-lettered | Accepted (2026-12-27) |
