package returns

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

var propT0 = time.Date(2026, 10, 24, 13, 0, 0, 0, time.UTC)

func propAuthorized() Authorized {
	return Authorized{AuthorizationID: "RA-1", OrderID: "ord-1", GroupNo: 1, VendorID: "V-1", NodeID: "n-1", Disposition: "ORIGIN_NODE", Method: "MAIL",
		Lines: []Line{{LineNo: 1, CatalogItemID: "c-1", Quantity: 1}}, ExpiresAt: propT0.Add(24 * time.Hour), AuthorizedAt: propT0}
}

// adviceHarness holds an Advice and the model of customer-returns' events as they arrive (twice, out of
// order): the first terminal fact wins, tracking numbers are a set in arrival order capped at five.
type adviceHarness struct {
	a          Advice
	authorized bool
	terminal   State // the first terminal fact wins
	tracks     []string
}

func (h *adviceHarness) authorize(t *rapid.T) {
	next, err := h.a.OnAuthorized(propAuthorized())
	if err != nil {
		t.Fatalf("OnAuthorized: %v", err)
	}
	h.a, h.authorized = next, true
}

func (h *adviceHarness) label(t *rapid.T) {
	n := fmt.Sprintf("TRK-%d", rapid.IntRange(1, 8).Draw(t, "trk"))
	next, err := h.a.OnLabelIssued(n)
	switch {
	case !h.authorized:
		if err == nil {
			t.Fatal("a label for an advice never authorized was accepted")
		}
		return
	case slices.Contains(h.tracks, n):
	case len(h.tracks) >= MaxTrackingNumbers:
		if err == nil {
			t.Fatalf("a sixth tracking number %s was accepted", n)
		}
		return
	default:
		h.tracks = append(h.tracks, n)
	}
	if err != nil {
		t.Fatalf("OnLabelIssued(%s): %v", n, err)
	}
	h.a = next
}

func (h *adviceHarness) cancel(t *rapid.T) {
	next, err := h.a.OnCancelled()
	if !h.authorized {
		if err == nil {
			t.Fatal("a cancellation for an advice never authorized was accepted")
		}
		return
	}
	if err != nil {
		t.Fatalf("OnCancelled: %v", err)
	}
	h.a = next
	if h.terminal == "" {
		h.terminal = StateCancelled
	}
}

func (h *adviceHarness) outcome(t *rapid.T) {
	next, err := h.a.RecordOutcome()
	if !h.authorized || h.terminal != "" {
		if !errors.Is(err, shared.ErrIllegalTransition) {
			t.Fatalf("an outcome in state %q: %v, want an illegal transition", h.a.State, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("RecordOutcome: %v", err)
	}
	h.a, h.terminal = next, StateOutcomeRecorded
}

func (h *adviceHarness) check(t *rapid.T) {
	want := State("")
	switch {
	case h.terminal != "":
		want = h.terminal
	case h.authorized:
		want = StateAuthorized
	}
	if h.a.State != want || h.a.Pollable() != (want == StateAuthorized) {
		t.Fatalf("state %q pollable=%v, model %q", h.a.State, h.a.Pollable(), want)
	}
	if h.authorized && !reflect.DeepEqual(h.a.TrackingNumbers, append([]string{}, h.tracks...)) {
		t.Fatalf("tracking numbers %v, model %v", h.a.TrackingNumbers, h.tracks)
	}
}

// TestReturnAdviceEventsProp: ReturnAuthorized, ReturnLabelIssued, ReturnCancelled and the vendor's outcome in any order and
// redelivered: no event before the authorization is accepted, the first terminal fact (cancellation or recorded outcome)
// wins and is final (a later redelivered authorization or cancellation keeps it), the tracking numbers are a capped, duplicate-free list in
// arrival order, and only an AUTHORIZED advice is pollable.
func TestReturnAdviceEventsProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		h := &adviceHarness{}
		t.Repeat(map[string]func(*rapid.T){"authorize": h.authorize, "label": h.label, "cancel": h.cancel, "outcome": h.outcome, "": h.check})
	})
}
