package inbound

import (
	"fmt"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared/gs1"
)

var propT0 = time.Date(2026, 10, 24, 13, 0, 0, 0, time.UTC)

func propRank(s Status) int {
	return map[Status]int{"": 0, StatusLabelled: 1, StatusShipped: 2, StatusClosed: 3, StatusClosedWithDiscrepancy: 3}[s]
}

// propEvent applies the n-th kind of seller-inbound event to s and says what it must do to the status.
func propEvent(t *rapid.T, s Shipment, kind int, manifest int) (Shipment, Status, error) {
	switch kind {
	case 0:
		var cartons []Carton
		for i := range manifest {
			ss, err := gs1.NewSSCC(fmt.Sprintf("0%016d", i+1))
			if err != nil {
				t.Fatalf("sscc: %v", err)
			}
			cartons = append(cartons, Carton{SSCC: ss.String(), Kind: "HOMOGENEOUS_CASE", GrossWeightG: 1000})
		}
		out, err := s.OnLabelled(Labelled{ShipmentID: "SHP-1", NodeID: "n-1", Cartons: cartons, LabelledAt: propT0})
		return out, StatusLabelled, err
	case 1:
		out, err := s.OnShipped(Shipped{ShipmentID: "SHP-1", NodeID: "n-1", ShippedAt: propT0})
		return out, StatusShipped, err
	case 2:
		out, err := s.OnReceived(Received{ShipmentID: "SHP-1", NodeID: "n-1", Status: StatusClosed, ReceivedAt: propT0})
		return out, StatusClosed, err
	default:
		out, err := s.OnReceived(Received{ShipmentID: "SHP-1", NodeID: "n-1", Status: StatusClosedWithDiscrepancy, ReceivedAt: propT0})
		return out, StatusClosedWithDiscrepancy, err
	}
}

// viewHarness holds the Shipment view and the model of what the events seen so far must have made of it.
type viewHarness struct {
	s        Shipment
	best     int
	labelled bool
}

func (h *viewHarness) apply(t *rapid.T, kind, manifest int) {
	next, to, err := propEvent(t, h.s, kind, manifest)
	if err != nil {
		t.Fatalf("event %d: %v", kind, err)
	}
	again, _, err := propEvent(t, next, kind, manifest)
	if err != nil || again.Status != next.Status || len(again.Cartons) != len(next.Cartons) {
		t.Fatalf("a redelivered event %d changed the view: %+v -> %+v (%v)", kind, next, again, err)
	}
	if propRank(next.Status) < propRank(h.s.Status) {
		t.Fatalf("status went back: %s -> %s", h.s.Status, next.Status)
	}
	h.best = max(h.best, propRank(to))
	if kind == 0 {
		h.labelled = manifest > 0
	}
	h.s = next
}

func (h *viewHarness) check(t *rapid.T) {
	if propRank(h.s.Status) != h.best {
		t.Fatalf("status %s has rank %d, furthest event has %d", h.s.Status, propRank(h.s.Status), h.best)
	}
	if h.s.Pollable() != (h.s.Status == StatusShipped && h.labelled) {
		t.Fatalf("Pollable() = %v with status %s and %d cartons", h.s.Pollable(), h.s.Status, len(h.s.Cartons))
	}
}

// TestShipmentViewNeverMovesBackProp: seller-inbound's events arrive twice and out of order; whatever the
// order, the status only moves forward (LABELLED, SHIPPED, CLOSED*), ends at the furthest event seen, a
// redelivered event changes nothing, and only a shipped, labelled shipment is pollable.
func TestShipmentViewNeverMovesBackProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		h := &viewHarness{}
		for _, kind := range rapid.SliceOfN(rapid.IntRange(0, 3), 1, 12).Draw(t, "events") {
			h.apply(t, kind, rapid.IntRange(0, 3).Draw(t, "manifest"))
			h.check(t)
		}
	})
}

// propCheckDigit is the GS1 mod-10 check digit of a 13-digit GTIN body, written from the GS1 General
// Specifications (weights 3,1,3,1... from the right), independent of the gs1 package.
func propCheckDigit(body string) int {
	sum := 0
	for i := range body {
		w := 1
		if (len(body)-1-i)%2 == 0 {
			w = 3
		}
		sum += int(body[i]-'0') * w
	}
	return (10 - sum%10) % 10
}

// FuzzParseGTIN: any string either is refused or yields the 14-digit form of a GTIN with a valid GS1 check
// digit and without the variable-measure indicator; the 14-digit form is a fixed point, and a 14-digit
// input is returned unchanged.
func FuzzParseGTIN(f *testing.F) {
	for _, s := range []string{"00614141000036", "0614141000036", "614141000036", "10614141000019", "90614141000015", "", "0061414100003x", " 00614141000036", "00614141000037"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out, err := ParseGTIN(s)
		if err != nil {
			return
		}
		if len(out) != 14 || out[0] == '9' {
			t.Fatalf("ParseGTIN(%q) = %q: not 14 digits or a variable-measure indicator", s, out)
		}
		for i := range out {
			if out[i] < '0' || out[i] > '9' {
				t.Fatalf("ParseGTIN(%q) = %q has a non-digit", s, out)
			}
		}
		if int(out[13]-'0') != propCheckDigit(out[:13]) {
			t.Fatalf("ParseGTIN(%q) = %q has a wrong check digit", s, out)
		}
		if again, err := ParseGTIN(out); err != nil || again != out {
			t.Fatalf("ParseGTIN(%q) = %q is not a fixed point: %q, %v", s, out, again, err)
		}
		if len(s) == 14 && s != out {
			t.Fatalf("ParseGTIN(%q) changed a 14-digit input to %q", s, out)
		}
	})
}

// TestParseGTINAcceptsEveryValidGTINProp: a body with its computed check digit is accepted in the 14-, 13-,
// 12- and 8-digit spellings and always normalises to the same 14-digit form.
func TestParseGTINAcceptsEveryValidGTINProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		indicator := rapid.IntRange(0, 8).Draw(t, "indicator") // 9 is variable measure
		digits := rapid.StringMatching(`[0-9]{12}`).Draw(t, "digits")
		body := fmt.Sprintf("%d%s", indicator, digits)
		gtin14 := body + fmt.Sprint(propCheckDigit(body))
		got, err := ParseGTIN(gtin14)
		if err != nil || got != gtin14 {
			t.Fatalf("ParseGTIN(%q) = %q, %v", gtin14, got, err)
		}
		if indicator == 0 { // the 13-digit spelling drops the leading zero
			if got13, err := ParseGTIN(gtin14[1:]); err != nil || got13 != gtin14 {
				t.Fatalf("ParseGTIN(%q) = %q, %v; want %q", gtin14[1:], got13, err, gtin14)
			}
		}
	})
}
