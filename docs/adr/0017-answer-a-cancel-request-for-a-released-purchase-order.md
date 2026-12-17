# ADR 0017: Answer a cancel request for a released purchase order

## Status

Accepted (2026-12-12).

## Context

A cancel of a sourcing group used to reach this context only as `FulfillmentCancelled`. Policy
CancelOnSourcingCancel cancels an ISSUED order. An order the vendor already acknowledged refuses with
`ErrCancelAfterAcknowledgement`, but the refusal is only logged: order-sourcing is never told and the vendor
may still ship. `PurchaseOrderCancelled` went to the analytics topic only, so no context could react to it either.

order-sourcing now asks first (its ADR 0023). Behind its `VENDOR_CANCEL_HANDSHAKE` flag it raises
`com.retailnetwork.commerce.order-sourcing.assignment.FulfillmentCancelRequested`
`{assignmentId, releaseNo, orderId, groupNo, reason}` (key `assignmentId`) for a RELEASED group on a VENDOR
node, and waits for the answer.

## Decision

- The sourcing consumer (`SOURCING_CONSUMER_GROUP`) also handles `FulfillmentCancelRequested`. Policy
  AnswerCancelRequest finds the order of exactly that release with `FindByRelease(assignmentId, releaseNo)`:
  - ISSUED: `Cancel` with reason `cancel requested: <reason>` raises `PurchaseOrderCancelled`;
  - ACCEPTED, SHIPMENT_PROCESSING or SHIPPED: the new `PurchaseOrder.RefuseCancel` records
    `cancelRefusedAt`, keeps the state and raises
    `com.retailnetwork.partner.vendor-connectivity.purchaseorder.PurchaseOrderCancelRefused`
    `{poNumber, assignmentId, releaseNo, state, reasonCode}` with `reasonCode` `CANCEL_AFTER_ACKNOWLEDGEMENT`.
    A second refusal of the same order raises nothing (a redelivery is also deduplicated by the inbox);
  - ACK_PROCESSING: a refusal is final, and the vendor's answer is not known yet, so nothing is answered.
    `PurchaseOrder.DeferCancel` holds the request on the order (`cancel_requested_at`, `cancel_request_reason`).
    A redelivered or second request while it is held is a no-op. `ApplyAckOutcome` answers it in the same
    command, and so in the same unit of work as the ack outcome (ProcessSubmission), sharing its version:
    - the ack settles to ACCEPTED: `PurchaseOrderAccepted`, then `PurchaseOrderCancelRefused` (once);
    - the ack transaction fails (back to ISSUED): the order is cancelled with the held reason and raises
      `PurchaseOrderCancelled`;
    - the ack settles to REJECTED: the marker is cleared and nothing extra is raised, because order-sourcing
      completes its cancel on `PurchaseOrderRejected`;
  - EXPIRED, REJECTED or CANCELLED: nothing. order-sourcing already holds that answer as
    `PurchaseOrderExpired`, `PurchaseOrderRejected` or `PurchaseOrderCancelled`;
  - an unknown release: nothing, logged.
- `PurchaseOrderCancelled` is now also published on `retailnetwork.vendor-connectivity.events`, and it still goes
  to the analytics topic. These are two CloudEvents, each with its own `id` and dataschema. The payload gains
  `releaseNo` (an additive v1 change).
- `PurchaseOrderCancelled` and `PurchaseOrderCancelRefused` carried `x-no-consumer-reason` until order-sourcing
  consumed them. order-sourcing now consumes both (its AsyncAPI on develop, order-sourcing ADR 0023), so the
  reason is gone from both messages.
- Migration 0007 adds the nullable `purchase_orders.cancel_refused_at`, `cancel_requested_at` and
  `cancel_request_reason` columns.
- CancelOnSourcingCancel (`FulfillmentCancelled`) and CancelOnReleaseWithdrawn (`FulfillmentReleaseWithdrawn`)
  are unchanged. Their refusal after an acknowledgement is still only logged, because order-sourcing has already
  cancelled by then.

## Consequences

- A cancel request now always gets an answer from this context, except when order-sourcing already has one.
- A refusal is final (it only follows an acceptance). The open question of an earlier draft, refusing in
  ACK_PROCESSING and letting order-sourcing treat the refusal as final only together with `PurchaseOrderAccepted`,
  was rejected: it spreads this context's in-flight state into order-sourcing. The cost of getting it wrong would
  be order-sourcing locking a group whose vendor never committed.
- The answer to a request that arrives in ACK_PROCESSING waits for the ack outcome, which normally comes within
  the transaction processing delay. order-sourcing's `VENDOR_CANCEL_ANSWER_TTL` covers a stuck outcome.
- Consumers of the integration topic see one more `PurchaseOrderCancelled` type there. They ignore it by type
  until they declare it.
