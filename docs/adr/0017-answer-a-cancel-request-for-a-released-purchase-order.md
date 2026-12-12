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
  - ACK_PROCESSING, ACCEPTED, SHIPMENT_PROCESSING or SHIPPED: the new `PurchaseOrder.RefuseCancel` records
    `cancelRefusedAt`, keeps the state and raises
    `com.retailnetwork.partner.vendor-connectivity.purchaseorder.PurchaseOrderCancelRefused`
    `{poNumber, assignmentId, releaseNo, state, reasonCode}` with `reasonCode` `CANCEL_AFTER_ACKNOWLEDGEMENT`.
    A second refusal of the same order raises nothing (a redelivery is also deduplicated by the inbox);
  - EXPIRED, REJECTED or CANCELLED: nothing. order-sourcing already holds that answer as
    `PurchaseOrderExpired`, `PurchaseOrderRejected` or `PurchaseOrderCancelled`;
  - an unknown release: nothing, logged.
- `PurchaseOrderCancelled` is now also published on `retailnetwork.vendor-connectivity.events`, and it still goes
  to the analytics topic. These are two CloudEvents, each with its own `id` and dataschema. The payload gains
  `releaseNo` (an additive v1 change).
- `PurchaseOrderCancelled` and `PurchaseOrderCancelRefused` carry `x-no-consumer-reason` until order-sourcing
  consumes them. order-sourcing keeps the flag off until then.
- Migration 0007 adds the nullable `purchase_orders.cancel_refused_at` column.
- CancelOnSourcingCancel (`FulfillmentCancelled`) and CancelOnReleaseWithdrawn (`FulfillmentReleaseWithdrawn`)
  are unchanged. Their refusal after an acknowledgement is still only logged, because order-sourcing has already
  cancelled by then.

## Consequences

- A cancel request now always gets an answer from this context, except when order-sourcing already has one.
- The refusal states include ACK_PROCESSING. If that acknowledgement fails, the order goes back to ISSUED and
  keeps `cancelRefusedAt`, so a later cancel request can still cancel it. The order-sourcing consumer must treat
  the refusal as final only together with the acceptance.
- Consumers of the integration topic see one more `PurchaseOrderCancelled` type there. They ignore it by type
  until they declare it.
