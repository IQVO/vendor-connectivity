Feature: Answering order-sourcing's cancel requests
  order-sourcing asks before it cancels a group released to a vendor node
  (FulfillmentCancelRequested). This context answers for the purchase order of
  that release: an ISSUED order is cancelled, an accepted one refuses once, and
  an order whose acknowledgement is processing waits for the ack outcome,
  because a refusal is final (ADR 0017).

  Background:
    Given vendor "V-1" is onboarded with an acknowledgement window of 120 minutes
    And node "N-1" of vendor "V-1" has a handling time of 60 minutes

  Scenario: A cancel request cancels an issued purchase order
    Given order-sourcing releases assignment "asg-1" to node "N-1" with required ship-by "2026-10-22T21:00:00Z" for 2 lines
    When order-sourcing requests the cancel of release 1 of assignment "asg-1"
    Then the purchase order of "asg-1" is in state "CANCELLED"
    And 1 "PurchaseOrderCancelled" events were published
    And 0 "PurchaseOrderCancelRefused" events were published

  Scenario: A cancel request after acceptance is refused once, even on redelivery
    Given order-sourcing releases assignment "asg-1" to node "N-1" with required ship-by "2026-10-22T21:00:00Z" for 2 lines
    And vendor "V-1" has accepted the purchase order of "asg-1"
    When order-sourcing delivers the cancel request of release 1 of assignment "asg-1" twice
    And order-sourcing requests the cancel of release 1 of assignment "asg-1"
    Then the purchase order of "asg-1" is in state "ACCEPTED"
    And 1 "PurchaseOrderCancelRefused" events were published
    And 0 "PurchaseOrderCancelled" events were published

  Scenario: A cancel request while the acceptance is processing is refused once it settles
    Given order-sourcing releases assignment "asg-1" to node "N-1" with required ship-by "2026-10-22T21:00:00Z" for 2 lines
    And vendor "V-1" submits "ACCEPT" for the purchase order of "asg-1"
    When order-sourcing delivers the cancel request of release 1 of assignment "asg-1" twice
    Then the purchase order of "asg-1" is in state "ACK_PROCESSING"
    And 0 "PurchaseOrderCancelRefused" events were published
    When the submission queue is processed
    Then the purchase order of "asg-1" is in state "ACCEPTED"
    And 1 "PurchaseOrderAccepted" events were published
    And 1 "PurchaseOrderCancelRefused" events were published
    And 0 "PurchaseOrderCancelled" events were published

  Scenario: A cancel request while a failing acknowledgement is processing cancels the order
    Given every transaction fails on purpose
    And vendor "V-1" is onboarded with an acknowledgement window of 120 minutes
    And node "N-1" of vendor "V-1" has a handling time of 60 minutes
    And order-sourcing releases assignment "asg-1" to node "N-1" with required ship-by "2026-10-22T21:00:00Z" for 2 lines
    And vendor "V-1" submits "ACCEPT" for the purchase order of "asg-1"
    When order-sourcing requests the cancel of release 1 of assignment "asg-1"
    Then 0 "PurchaseOrderCancelled" events were published
    When the submission queue is processed
    Then the purchase order of "asg-1" is in state "CANCELLED"
    And 1 "PurchaseOrderCancelled" events were published
    And 0 "PurchaseOrderCancelRefused" events were published

  Scenario: A cancel request while a rejection is processing needs no extra answer
    Given order-sourcing releases assignment "asg-1" to node "N-1" with required ship-by "2026-10-22T21:00:00Z" for 2 lines
    And vendor "V-1" submits "REJECT" for the purchase order of "asg-1"
    When order-sourcing requests the cancel of release 1 of assignment "asg-1"
    And the submission queue is processed
    Then the purchase order of "asg-1" is in state "REJECTED"
    And 1 "PurchaseOrderRejected" events were published
    And 0 "PurchaseOrderCancelRefused" events were published
    And 0 "PurchaseOrderCancelled" events were published
