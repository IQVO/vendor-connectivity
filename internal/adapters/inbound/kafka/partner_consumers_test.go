package kafka_test

import (
	"context"
	"errors"
	"reflect"
	"regexp"
	"testing"

	kafkaconsumer "github.com/claudioed/vendor-connectivity/internal/adapters/inbound/kafka"
)

// approved is a PartnerApplicationApproved message shaped as partner-onboarding
// publishes it (subject = applicationId).
func approved(id string, data m) []byte {
	return event(id, kafkaconsumer.TypePartnerApplicationApproved, "app-1", data)
}

func approval(partnerID string, lanes []string, window any) m {
	d := m{"applicationId": "app-1", "partnerId": partnerID, "legalName": "Northwind Study Vendor", "lanes": lanes,
		"approvedAt": "2026-12-27T12:00:00Z", "somethingNew": true}
	if window != nil {
		d["ackWindowMinutes"] = window
	}
	return d
}

func partners(f *fixture) *kafkaconsumer.Consumer {
	return f.consumer(kafkaconsumer.PartnerOnboardingHandlers)
}

func TestApprovedVendorApplicationOnboardsTheAccount(t *testing.T) {
	f := newFixture(t)
	c := partners(f)
	msg := approved("pa-1", approval("vendor-north.01", []string{"SELLER", "VENDOR"}, 120))
	for range 2 { // the redelivery carries the same id and is skipped
		if err := c.HandleMessage(t.Context(), msg); err != nil {
			t.Fatal(err)
		}
	}
	got, err := f.svc.GetVendor(t.Context(), "vendor-north.01")
	if err != nil || got.Name != "Northwind Study Vendor" || got.AckWindowMinutes != 120 || got.State != "ACTIVE" {
		t.Fatalf("account = %+v %v", got, err)
	}
	var names []string
	for _, e := range f.store.Outbox().Events() {
		names = append(names, e.EventName())
	}
	if !reflect.DeepEqual(names, []string{"VendorOnboarded", "VendorOnboarded"}) { // V-1 of the fixture, then this one
		t.Fatalf("outbox = %v", names)
	}
}

func TestSellerOnlyApprovalAndOtherPartnerTypesAreIgnored(t *testing.T) {
	f := newFixture(t)
	c := partners(f)
	before := f.store.Counts()
	const prefix = "com.retailnetwork.partner.partner-onboarding.partnerapplication.PartnerApplication"
	msgs := [][]byte{approved("pa-2", approval("seller-only", []string{"SELLER"}, nil))}
	for i, name := range []string{"Submitted", "ReviewStarted", "Rejected", "Withdrawn"} {
		msgs = append(msgs, event("pa-other-"+name, prefix+name, "app-1", approval("other", []string{"VENDOR"}, 60+i)))
	}
	for _, msg := range msgs {
		if err := c.HandleMessage(t.Context(), msg); err != nil {
			t.Fatal(err)
		}
	}
	if after := f.store.Counts(); after != before {
		t.Fatalf("store changed: %+v -> %+v", before, after)
	}
}

func TestAnExistingAccountIsLeftUnchangedAndTheMessageIsProcessed(t *testing.T) {
	f := newFixture(t)
	if err := partners(f).HandleMessage(t.Context(), approved("pa-3", approval("V-1", []string{"VENDOR"}, 60))); err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.GetVendor(t.Context(), "V-1")
	if err != nil || got.Name != "Carrier A" || got.AckWindowMinutes != 240 {
		t.Fatalf("account = %+v %v", got, err)
	}
}

func TestInvalidApprovalsAreDeadLetteredAtOnce(t *testing.T) {
	long := make([]byte, 121)
	for i := range long {
		long[i] = 'a'
	}
	longName := approval("v-long", []string{"VENDOR"}, 60)
	longName["legalName"] = string(long)
	for name, data := range map[string]m{
		"no lanes":         approval("v-2", nil, 60),
		"wrong shape":      {"partnerId": 7, "lanes": []string{"VENDOR"}},
		"no partner id":    approval("", []string{"VENDOR"}, 60),
		"no ack window":    approval("v-2", []string{"VENDOR"}, nil),
		"window too short": approval("v-2", []string{"VENDOR"}, 59),
		"name too long":    longName,
	} {
		f := newFixture(t)
		before := f.store.Counts()
		reader := newFakeReader(approved("pa-bad", data))
		if err := runUntilCommits(t, partners(f), reader, 1); !errors.Is(err, context.Canceled) {
			t.Fatalf("%s: Run = %v", name, err)
		}
		if got := f.dlq.published(); len(got) != 1 || got[0].Topic != "src.dlq" {
			t.Errorf("%s: dlq = %+v", name, got)
		}
		if after := f.store.Counts(); after != before {
			t.Errorf("%s: store changed (a claimed inbox id would block a DLQ replay): %+v", name, after)
		}
	}
}

// TestPartnerIDContractAgainstTheDomainID records that this context accepts
// every partnerId of the pattern partner-onboarding declares (ADR 0020). An id
// that starts with a punctuation mark is outside that pattern and the domain's
// id grammar refuses it, so the approval is dead-lettered, never silently
// dropped.
func TestPartnerIDContractAgainstTheDomainID(t *testing.T) {
	contract := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	sixtyFour := "a123456789012345678901234567890123456789012345678901234567890123"
	for id, accepted := range map[string]bool{
		"a": true, "Z9": true, "acme.co_north-1": true, "a-": true, "a.": true, sixtyFour: true,
		".acme": false, "_acme": false, "-acme": false,
	} {
		if got := contract.MatchString(id); got != accepted {
			t.Fatalf("%q: matches the contract = %v, want %v", id, got, accepted)
		}
		f := newFixture(t)
		err := partners(f).HandleMessage(t.Context(), approved("pa-id", approval(id, []string{"VENDOR"}, 60)))
		_, getErr := f.svc.GetVendor(t.Context(), id)
		if accepted && (err != nil || getErr != nil) {
			t.Errorf("%q: handle = %v, get = %v, want onboarded", id, err, getErr)
		}
		if !accepted && (err == nil || getErr == nil) {
			t.Errorf("%q: handle = %v, get = %v, want refused", id, err, getErr)
		}
	}
}

func TestNewPartnerOnboardingConsumerReadsTheProducerTopic(t *testing.T) {
	f := newFixture(t)
	c := kafkaconsumer.NewPartnerOnboardingConsumer([]string{"127.0.0.1:1"}, "g", f.svc, nil)
	if c.Topic != "retailnetwork.partner-onboarding.events" || c.Name == "" || c.DLQ == nil {
		t.Fatalf("consumer = %+v", c)
	}
	if _, ok := c.Handlers["com.retailnetwork.partner.partner-onboarding.partnerapplication.PartnerApplicationApproved"]; !ok || len(c.Handlers) != 1 {
		t.Fatalf("handlers = %d", len(c.Handlers))
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
}
