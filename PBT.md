# Property-based and fuzz tests

> Fleet rule: `.claude/rules/fleet/property-and-fuzz-testing.md`. Run: `make prop` (rapid, 1000 checks), `make fuzz-smoke` (every `Fuzz*`, 10s each). CI: job `prop-fuzz` in `ci.yml`; nightly: `fuzz-nightly.yml`.

All tests use the in-memory doubles or pure functions (no Docker, no network); the `integration`-tagged tests are not in scope.

## Fuzz targets (Go native fuzzing)

| Target | Package | Contract |
|---|---|---|
| `FuzzConsumersHandleEventData` | `internal/adapters/inbound/kafka` | A valid CloudEvents 1.0 envelope of any consumed type (all 20 types of the six consumers) around ANY `data` never panics and ends as nil, a dead-letter (`errPoison`) or, for `FulfillmentReleasedToNode` only, the retryable `ports.ErrNodeNotKnown` (Observation 1). A message that applied once is a no-op when redelivered. Real use cases over the memory store. |
| `FuzzConsumersHandleRawMessage` | `internal/adapters/inbound/kafka` | Any bytes on a topic never panic the consumer and always return nil (a non-CloudEvent is logged and skipped, the partition never blocks). |
| `FuzzCallToolArguments` | `internal/adapters/inbound/mcp` | Any JSON arguments to any of the nine read tools, through a real in-memory MCP session: no panic, no infrastructure detail (a DSN) in the result, no read after a refusal, and a failure carries a REST slug (or the SDK's input-schema refusal) after exactly one read. |
| `FuzzPollToolQuery` | `internal/adapters/inbound/mcp` | `poll_purchase_orders` / `poll_inbound_shipments`: a createdAfter that is not RFC 3339 or a negative limit is `validation-failed` before any read; otherwise vendor, node, token, limit and moment reach the read exactly as given. |
| `FuzzParseSkillRequest` | `internal/adapters/inbound/a2a` | The first message part of any shape never panics the parser: one JSON document with a skill name, or a 400 `malformed-skill-request`. |
| `FuzzSkillRun` | `internal/adapters/inbound/a2a` | Any argument bytes reach exactly one outcome (result or problem); the neighbour is called at most once and only for decodable arguments with non-blank ids without NUL; a NUL id is 404; no problem leaks infrastructure detail. |
| `FuzzUnknownSkill` | `internal/adapters/inbound/a2a` | A skill name this agent does not offer is always a 400 `unknown-skill` with no call. |
| `FuzzDecodeStrictAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/a2a` | (kit) `decodeStrict` accepts exactly one JSON value or the documented empty document. |
| `FuzzDecodeJSONAcceptsOnlyOneJSONValue`, `FuzzDecodeOptionalJSONAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/http` | (kit) request bodies: exactly one JSON value, a stray closing bracket is never accepted. |
| `FuzzContainsNULAgreesWithJSONStrings` | `internal/adapters/inbound/http` | (kit) `containsNUL` agrees with the decoded string. |
| `FuzzDecodeCursor`, `FuzzLimitAndCursorQuery` | `internal/adapters/inbound/http/page` | (kit) the cursor and limit parsers never panic; an accepted cursor round-trips. |
| `FuzzDecodeTokens` | `internal/application/usecases` | Any nextToken string never panics the three poll-token decoders; an accepted token names a non-empty position and round-trips; a refusal is always `ErrInvalidCursor`. |
| `FuzzParseGTIN` | `internal/domain/inbound` | An accepted GTIN is the 14-digit form with a valid GS1 check digit (computed independently), not variable-measure, a fixed point of the parser, and unchanged if it was already 14 digits. |

## Properties (pgregory.net/rapid)

| Test | Package | Property |
|---|---|---|
| `TestPurchaseOrderLifecycleProp` | `internal/domain/purchaseorder` | Model/state-machine test of the richest aggregate: random acknowledgement (partial, wrong quantity, duplicate line, bad decision, at/around `ackBy`), ack outcome, cancel, expire, deferred cancel, refuse, labels (clashes, blanks), label plan, shipment confirmation and outcome. Every outcome (which error, how many events, which state, one version step per change) matches an independent model, and every reachable state round-trips `Snapshot`/`Restore`. |
| `TestComputeAckByProp`, `TestNumberForProp` | `internal/domain/purchaseorder` | `ackBy` is the earlier of the two bounds, in UTC; `poNumber` is deterministic and separates releases. |
| `TestVendorAccountLifecycleProp`, `TestOnboardAckWindowBoundsProp` | `internal/domain/vendor` | Suspend/Reinstate: only a real change bumps the version once and raises one event (A8); `Restore(Snapshot())` round-trips; the ack window is accepted exactly between 60 and 1440 minutes. |
| `TestSubmissionLifecycleProp`, `TestReceiveRejectsBadInputProp` | `internal/domain/submission` | The outcome is set once and never before `notBefore`; attempts are counted until then; inconsistent outcomes are refused; payload must be valid JSON, delay not negative. |
| `TestNodeStatusEventsProp`, `TestNodeProfileRevisionNeverGoesBackProp`, `TestEnsureOwnedByProp` | `internal/domain/network` | RETIRED is final and redelivery is idempotent; a profile revision never goes back; a node is visible to exactly its operating vendor. |
| `TestShipmentViewNeverMovesBackProp` | `internal/domain/inbound` | seller-inbound events in any order and redelivered: the status only moves forward and ends at the furthest event; only a shipped, labelled shipment is pollable. |
| `TestParseGTINAcceptsEveryValidGTINProp` | `internal/domain/inbound` | A body plus its computed check digit is always accepted, in the 14- and 13-digit spellings. |
| `TestReturnAdviceEventsProp` | `internal/domain/returns` | customer-returns events and the vendor outcome in any order: nothing before the authorization, the first terminal fact wins, tracking numbers are a capped duplicate-free list in arrival order. |
| `TestValidIDGrammarProp`, `TestValidTextNProp` | `internal/domain/shared` | `ValidID` accepts exactly its documented grammar; accepted text is trimmed, non-blank, within the limit, without control characters. |
| `TestPollPurchaseOrdersPaginationProp` | `internal/application/usecases` | Following `nextToken` with any limit visits every order of the vendor (or one node) exactly once, oldest first with the poNumber breaking ties; only a full page carries a token; a token is refused for another vendor. |
| `TestTokenRoundTripProp` | `internal/application/usecases` | Every order and shipment position a poll can issue decodes back to itself. |
| `TestCursorRoundTripProp`, `TestPagesConcatenateToTheFullListProp`, `TestLimitProp` | `internal/adapters/inbound/http/page` | (kit) the fleet cursor/limit contract. |

Mutation check: 35 mutants (boundary flips, dropped guards, swapped orderings, leaked errors, the fix below reverted) were applied one at a time; every one is killed by the property or fuzz target named for it (`~/.hermes/cache/scratch/pbt/vendor-connectivity-mut.py`).

## Not covered, and why

- The write use cases (`SubmitAcknowledgement`, `RequestLabel`, the submission processor) and the REST handlers have example and BDD tests only; the aggregate they drive is covered by the model test.
- Projector replay and database-backed behaviour (Postgres repositories, the outbox relay): integration tests (testcontainers) cover them.
- `return advice` / `inbound shipment` polls reuse the pagination shape of the order poll; only the order poll has the pagination property (the token round trip covers the other two).

## Findings

1. **A shipment confirmation with an empty `trackingNumbers` list moved an ACCEPTED order that holds no label to SHIPMENT_PROCESSING** (found by `TestPurchaseOrderLifecycleProp`, shrunk to: accept, then confirm with no tracking numbers). The empty list "matched" the zero labels, but `Restore` rejects a SHIPMENT_PROCESSING order without a label, so every later read of the order and the submission processor failed with `invalid snapshot` (reproduced through the use cases and the memory store). Fixed in its own commit (`SubmitShipmentConfirmation` returns `ErrConfirmWithoutLabel`, the 409 the contract already gives for any other mismatch, A20) with a regression test; the model test and the mutant "fix reverted" pin it. The Postgres repository restores on load as well, so the production path had the same effect.

## Observations (no behaviour changed)

1. `FulfillmentReleasedToNode` for a node the VendorNodeView has not seen yet returns the retryable `ports.ErrNodeNotKnown` from the consumer by design (A4: the run loop retries with backoff, then dead-letters). The kafka fuzz oracle allows exactly that error for that one event type; every other outcome must be nil or `errPoison`.
2. `wire.py` placed the `prop`/`fuzz-smoke` Make targets between the `check` target and its comment; moved the comment back (cosmetic).

- cloudevents.Decode tolerates member order and numbers beyond float64 inside `data` (harness-template decision 0003): the SDK failed the envelope, dropped the members after `data` or cut `data` short, so a valid event was rejected as not-a-CloudEvent. `cloudevents_order_test.go` pins it.
