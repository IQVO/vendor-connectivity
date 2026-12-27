package usecases_test

import (
	"bytes"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/claudioed/vendor-connectivity/internal/application/requests"
	"github.com/claudioed/vendor-connectivity/internal/application/usecases"
	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
	"github.com/claudioed/vendor-connectivity/internal/domain/vendor"
)

const partnerApproved = "com.retailnetwork.partner.partner-onboarding.partnerapplication.PartnerApplicationApproved"

// capture is a text log sink the warning assertions read.
type capture struct{ buf bytes.Buffer }

func (c *capture) logger() *slog.Logger { return slog.New(slog.NewTextHandler(&c.buf, nil)) }

func (c *capture) requireWarning(t *testing.T, parts ...string) {
	t.Helper()
	out := c.buf.String()
	for _, p := range append([]string{"level=WARN"}, parts...) {
		if !strings.Contains(out, p) {
			t.Errorf("log lacks %q: %s", p, out)
		}
	}
}

func TestOnPartnerApprovedOnboardsTheVendorOnce(t *testing.T) {
	h := newHarness(t, usecases.Config{})
	in := requests.OnboardVendor{VendorID: "acme.north_1", Name: "North Vendor", AckWindowMinutes: 120}
	h.must(h.svc.OnPartnerApproved(h.ctx, "app-evt-1", partnerApproved, in))
	h.must(h.svc.OnPartnerApproved(h.ctx, "app-evt-1", partnerApproved, in)) // redelivery

	got, err := h.svc.GetVendor(h.ctx, "acme.north_1")
	h.must(err)
	if got.Name != "North Vendor" || got.AckWindowMinutes != 120 || got.State != "ACTIVE" {
		t.Fatalf("account = %+v", got)
	}
	if names := h.eventNames(); !reflect.DeepEqual(names, []string{"VendorOnboarded"}) {
		t.Fatalf("outbox = %v", names)
	}
	if n := h.store.Counts().Inbox; n != 1 {
		t.Fatalf("inbox rows = %d", n)
	}
}

func TestOnPartnerApprovedLeavesAnExistingAccountUnchanged(t *testing.T) {
	logs := &capture{}
	h := newHarness(t, usecases.Config{Logger: logs.logger()})
	h.onboard("V-1")
	h.must(h.svc.OnPartnerApproved(h.ctx, "app-evt-2", partnerApproved,
		requests.OnboardVendor{VendorID: "V-1", Name: "Another Name", AckWindowMinutes: 60}))

	got, err := h.svc.GetVendor(h.ctx, "V-1")
	h.must(err)
	if got.Name != "Vendor V-1" || got.AckWindowMinutes != 240 {
		t.Fatalf("account changed: %+v", got)
	}
	if names := h.eventNames(); !reflect.DeepEqual(names, []string{"VendorOnboarded"}) {
		t.Fatalf("outbox = %v", names)
	}
	if h.store.Counts().Inbox != 1 {
		t.Fatal("the message is processed: its id is claimed")
	}
	logs.requireWarning(t, "account already exists", "V-1")
}

func TestOnPartnerApprovedRefusesInvalidDataAndClaimsNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		in   requests.OnboardVendor
		want error
	}{
		"no id":           {requests.OnboardVendor{Name: "N", AckWindowMinutes: 60}, shared.ErrValidation},
		"blank name":      {requests.OnboardVendor{VendorID: "V-2", Name: " ", AckWindowMinutes: 60}, shared.ErrValidation},
		"no window":       {requests.OnboardVendor{VendorID: "V-2", Name: "N"}, vendor.ErrAckWindowOutOfRange},
		"window too long": {requests.OnboardVendor{VendorID: "V-2", Name: "N", AckWindowMinutes: 1441}, vendor.ErrAckWindowOutOfRange},
	} {
		h := newHarness(t, usecases.Config{})
		err := h.svc.OnPartnerApproved(h.ctx, "app-evt-3", partnerApproved, tc.in)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
		if c := h.store.Counts(); c.Inbox != 0 || len(h.eventNames()) != 0 {
			t.Errorf("%s: inbox = %d, outbox = %v: nothing may be committed", name, c.Inbox, h.eventNames())
		}
	}
}
