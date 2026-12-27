Feature: Onboarding from an approved partner application
  A PartnerApplicationApproved of partner-onboarding with the VENDOR lane
  creates the vendor account. An account that already exists is left as it is.

  Scenario: An approved vendor application onboards the vendor
    When partner-onboarding approves "acme-vendor" as "Acme Study Vendor" for lanes "VENDOR" with an acknowledgement window of 120 minutes
    And I send GET "/vendors/acme-vendor"
    Then the response status is 200
    And the response field "state" is "ACTIVE"
    And the response field "name" is "Acme Study Vendor"
    And the response field "ackWindowMinutes" is "120"
    And the outbox event types are "VendorOnboarded"

  Scenario: A seller-only application creates no vendor account
    When partner-onboarding approves "acme-seller" as "Acme Study Seller" for lanes "SELLER" with no acknowledgement window
    And I send GET "/vendors/acme-seller"
    Then the response status is 404

  Scenario: An approval of an existing vendor changes nothing
    Given vendor "V-1" is onboarded with an acknowledgement window of 120 minutes
    When partner-onboarding approves "V-1" as "Another Name" for lanes "VENDOR" with an acknowledgement window of 600 minutes
    And I send GET "/vendors/V-1"
    Then the response status is 200
    And the response field "ackWindowMinutes" is "120"
    And the outbox event types are "VendorOnboarded"
