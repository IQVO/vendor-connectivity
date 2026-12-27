# ADR 0020: Onboard the vendor account from an approved partner application

## Status

Accepted (2026-12-27). Adds one consumed event type, one consumer and one consumer group variable. No published
event, REST operation or table changes. `POST /vendors` (`onboardVendor`) stays as it is.

## Context

A company now applies to the network in the partner-onboarding context, and a partner manager reviews the
application there. An approval with the `VENDOR` lane has to become a vendor account here without anyone typing it
again. The network makes no sibling calls for this: partner-onboarding publishes the decision and each account
owner creates its own account. partner-onboarding was being built in parallel when this was decided, so the
contract below is restated from the orchestrator's plan, not pinned from the producer's spec.

## Decision

Consume `PartnerApplicationApproved` (Conformist) from `retailnetwork.partner-onboarding.events`, under the
mandatory group `APPLICATION_CONSUMER_GROUP`, built by `newConsumer` like every other consumer (it waits for the
topic, [ADR 0018](./0018-consumers-wait-for-their-topics-before-joining.md); it dead-letters to `<topic>.dlq`).

Full `type`: `com.retailnetwork.partner.partner-onboarding.partnerapplication.PartnerApplicationApproved`. Every
other type on the topic is ignored.

| `data` field | Use here |
| --- | --- |
| `lanes` | Without `VENDOR` the event is ignored. An empty or missing set is invalid. |
| `partnerId` | `vendorId` |
| `legalName` | account `name` |
| `ackWindowMinutes` | account `ackWindowMinutes` (60..1440) |

Contact data is never in the event, and nothing from `data` except the id is logged.

- The policy `OnPartnerApproved` runs the same onboarding step as `POST /vendors`, so it publishes
  `VendorOnboarded`. The inbox claim, the account row and the outbox row are one transaction.
- An account that already exists is left unchanged, even when the name or the window differ. A warning is logged
  and the message is committed. A concurrent `POST /vendors` for the same id ends the same way: the losing insert
  is a concurrent update, the unit is run once more and finds the account.
- Data this context refuses (decode error, invalid id or name, window out of range, no lanes) is dead-lettered at
  once. Nothing is committed, the inbox claim included, so a replay from the dead-letter topic is applied.

The chart value `config.applicationConsumerGroup` defaults to `vendor-connectivity-application`, unlike the other
group values, so values files written before this consumer keep rendering. The binary has no default.

## Consequences

- **The two id grammars differ.** partner-onboarding declares `partnerId` as `^[A-Za-z0-9._-]{1,64}$`. This
  context's ids (`shared.ValidID`) must also start with a letter or a digit. An approved application whose
  `partnerId` starts with `.`, `_` or `-` is dead-lettered here: the application reads `APPROVED` there and no
  vendor account exists. The fix is either the producer requiring a leading letter or digit, or this context
  widening its id grammar (which also governs every other aggregate id); it is not decided here.
  `TestPartnerIDContractAgainstTheDomainID` states the current behaviour. This context also accepts `:`, which the
  producer never sends.
- A `legalName` with a control character inside it is refused here the same way.
- The contract copy in `apis/asyncapi.yaml` is hand-restated. When `IQVO/partner-onboarding` has
  `apis/asyncapi.yaml` on develop, compare it and register the copy this repo depends on in
  `contracts/pinned.json`.
- Deployments that start the binary without the chart must set `APPLICATION_CONSUMER_GROUP`.
