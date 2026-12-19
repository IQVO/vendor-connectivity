package returns

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

var (
	propT0   = time.Date(2026, 10, 24, 13, 0, 0, 0, time.UTC)
	propZone = time.FixedZone("BRT", -3*60*60)
)

// adviceModel is the oracle of a ReturnAdviceView row fed by customer-returns' events (delivered
// twice, out of order) and the vendor's outcome, written from the package doc (ADR 0014, A33): the
// row appears AUTHORIZED, the latest authorization's facts win but never move the state, the first
// terminal fact (cancellation or recorded outcome) is final, tracking numbers are a duplicate-free
// list in arrival order capped at MaxTrackingNumbers.
type adviceModel struct {
	auth     *Authorized // the latest accepted authorization; nil before the first
	terminal State
	tracks   []string
}

type adviceHarness struct {
	a   Advice
	m   adviceModel
	cov *modelCoverage
}

func (h *adviceHarness) state() State {
	switch {
	case h.m.terminal != "":
		return h.m.terminal
	case h.m.auth != nil:
		return StateAuthorized
	}
	return ""
}

// want is the row the model predicts, written field by field.
func (h *adviceHarness) want() Advice {
	e := h.m.auth
	if e == nil {
		return Advice{}
	}
	expires := time.Time{}
	if !e.ExpiresAt.IsZero() {
		expires = e.ExpiresAt.UTC()
	}
	return Advice{AuthorizationID: e.AuthorizationID, OrderID: e.OrderID, GroupNo: e.GroupNo, VendorID: e.VendorID, NodeID: e.NodeID,
		Disposition: e.Disposition, Method: e.Method, State: h.state(), Lines: slices.Clone(e.Lines),
		TrackingNumbers: append([]string{}, h.m.tracks...), ReadyAt: e.AuthorizedAt.UTC(), ExpiresAt: expires, AuthorizedAt: e.AuthorizedAt.UTC()}
}

func adviceLinesN(n, qty int) []Line {
	out := make([]Line, n)
	for i := range out {
		out[i] = Line{LineNo: i + 1, CatalogItemID: fmt.Sprintf("c-%d", i+1), Quantity: qty, OwnerRef: "seller-1"}
	}
	return out
}

// drawAuthorized draws a ReturnAuthorized of RA-1: one of two valid versions (a redelivery may
// carry other facts) or one with a single fault, and the fault's name ("" when valid).
func drawAuthorized(t *rapid.T) (Authorized, string) {
	e := Authorized{AuthorizationID: "RA-1", OrderID: "ord-1", GroupNo: 1, VendorID: "V-1", NodeID: "n-1", Disposition: "ORIGIN_NODE", Method: "MAIL",
		Lines: adviceLinesN(1, 1), ExpiresAt: propT0.Add(24 * time.Hour).In(propZone), AuthorizedAt: propT0.In(propZone)}
	switch rapid.IntRange(0, 11).Draw(t, "authKind") {
	case 0, 1, 2:
		return e, ""
	case 3: // a later version: other node, lines at the bounds, no expiry
		e.NodeID, e.GroupNo, e.Method, e.ExpiresAt, e.AuthorizedAt = "n-2", 2, "DROP_OFF", time.Time{}, propT0.Add(time.Hour)
		e.Lines = adviceLinesN(MaxAdviceLines, shared.MaxInt32)
		return e, ""
	case 4:
		e.AuthorizationID = rapid.SampledFrom([]string{"", "-RA"}).Draw(t, "authId")
	case 5:
		e.NodeID = "n 1"
	case 6:
		e.VendorID = ""
	case 7:
		e.AuthorizedAt = time.Time{}
	case 8:
		e.Lines = rapid.SampledFrom([][]Line{nil, adviceLinesN(MaxAdviceLines+1, 1)}).Draw(t, "lines")
	case 9:
		e.Lines = adviceLinesN(1, rapid.SampledFrom([]int{0, -1, shared.MaxInt32 + 1}).Draw(t, "qty"))
	case 10:
		e.Lines = []Line{{LineNo: 1, CatalogItemID: "c 1", Quantity: 1}}
	default:
		e.Lines = adviceLinesN(2, 3)
		return e, ""
	}
	return e, "invalid"
}

func (h *adviceHarness) authorize(t *rapid.T) {
	e, fault := drawAuthorized(t)
	next, err := h.a.OnAuthorized(e)
	if fault != "" {
		h.cov.ran("refused:authorize")
		if !errors.Is(err, shared.ErrValidation) || !reflect.DeepEqual(next, Advice{}) {
			t.Fatalf("OnAuthorized(%+v) = %+v, %v; want a validation error", e, next, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("OnAuthorized: %v", err)
	}
	if h.m.auth == nil {
		h.cov.ran("ok:authorize:first")
	} else {
		h.cov.ran("ok:authorize:redeliver")
	}
	e.Lines = slices.Clone(e.Lines)
	h.m.auth, h.a = &e, next
}

func drawTracking(t *rapid.T) (string, bool) {
	switch rapid.IntRange(0, 9).Draw(t, "trkKind") {
	case 0:
		return rapid.SampledFrom([]string{"", " TRK-1", "TRK\x00"}).Draw(t, "badTrk"), false
	case 1:
		return strings.Repeat("t", 65), false
	case 2:
		return strings.Repeat("t", 64), true
	default:
		return fmt.Sprintf("TRK-%d", rapid.IntRange(1, 7).Draw(t, "trk")), true
	}
}

func (h *adviceHarness) label(t *rapid.T) {
	n, valid := drawTracking(t)
	next, err := h.a.OnLabelIssued(n)
	var outcome string
	switch {
	case h.m.auth == nil:
		outcome = "refused:label:unseen"
	case !valid:
		outcome = "refused:label:invalid"
	case slices.Contains(h.m.tracks, n):
		outcome = "noop:label:dup"
	case len(h.m.tracks) >= MaxTrackingNumbers:
		outcome = "refused:label:cap"
	default:
		outcome = "ok:label"
		h.m.tracks = append(h.m.tracks, n)
	}
	h.cov.ran(outcome)
	if strings.HasPrefix(outcome, "refused") {
		if !errors.Is(err, shared.ErrValidation) || !reflect.DeepEqual(next, Advice{}) {
			t.Fatalf("OnLabelIssued(%q) [%s] = %+v, %v; want a validation error", n, outcome, next, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("OnLabelIssued(%q) [%s]: %v", n, outcome, err)
	}
	h.a = next
}

func (h *adviceHarness) cancel(t *rapid.T) {
	next, err := h.a.OnCancelled()
	if h.m.auth == nil {
		h.cov.ran("refused:cancel:unseen")
		if !errors.Is(err, shared.ErrValidation) {
			t.Fatalf("a cancellation for an advice never authorized: %v", err)
		}
		return
	}
	h.cov.ran("ok:cancel")
	if err != nil {
		t.Fatalf("OnCancelled: %v", err)
	}
	if h.m.terminal == "" {
		h.m.terminal = StateCancelled
	}
	h.a = next
}

func (h *adviceHarness) recordOutcome(t *rapid.T) {
	next, err := h.a.RecordOutcome()
	if h.state() != StateAuthorized {
		h.cov.ran("refused:outcome")
		if !errors.Is(err, shared.ErrIllegalTransition) || !reflect.DeepEqual(next, Advice{}) {
			t.Fatalf("an outcome in state %q: %+v, %v; want an illegal transition", h.state(), next, err)
		}
		return
	}
	h.cov.ran("ok:outcome")
	if err != nil {
		t.Fatalf("RecordOutcome: %v", err)
	}
	h.m.terminal, h.a = StateOutcomeRecorded, next
}

// checkOutcome is the observe command of the vendor's write: the node, then the vendor, then the
// state are judged against the advice, and nothing changes.
func (h *adviceHarness) checkOutcome(t *rapid.T) {
	o := Outcome{AuthorizationID: "RA-1", VendorID: "V-1", NodeID: "n-1", ReceivedAt: propT0, Lines: []OutcomeLine{{CatalogItemID: "c-1", QtyRestockable: 1}}}
	if h.m.auth != nil {
		o.NodeID = h.m.auth.NodeID
	}
	switch rapid.IntRange(0, 3).Draw(t, "mismatch") {
	case 0:
		o.NodeID = "n-other"
	case 1:
		o.VendorID = "V-2"
	}
	err := h.a.CheckOutcome(o)
	var want error
	switch {
	case h.m.auth == nil || o.NodeID != h.m.auth.NodeID || o.VendorID != h.m.auth.VendorID:
		h.cov.ran("refused:check:owner")
		want = shared.ErrValidation
	case h.state() != StateAuthorized:
		h.cov.ran("refused:check:state")
		want = shared.ErrIllegalTransition
	default:
		h.cov.ran("ok:check")
	}
	if (want == nil) != (err == nil) || (want != nil && !errors.Is(err, want)) {
		t.Fatalf("CheckOutcome(%+v) in %q = %v, want %v", o, h.state(), err, want)
	}
}

func (h *adviceHarness) check(t *rapid.T) {
	if want := h.want(); !reflect.DeepEqual(h.a, want) {
		t.Fatalf("advice %+v\nmodel  %+v", h.a, want)
	}
	if h.a.Pollable() != (h.state() == StateAuthorized) {
		t.Fatalf("Pollable = %v in state %q", h.a.Pollable(), h.state())
	}
}

func runAdviceModel(t *rapid.T, cov *modelCoverage) {
	h := &adviceHarness{cov: cov}
	cov.repeat(t, map[string]func(*rapid.T){
		"authorize": h.authorize, "label": h.label, "cancel": h.cancel, "outcome": h.recordOutcome, "checkOutcome": h.checkOutcome,
	}, h.check, func() string { return "state:" + string(h.state()) })
}

// TestReturnAdviceModelProp: ReturnAuthorized, ReturnLabelIssued, ReturnCancelled, the vendor's
// CheckOutcome and RecordOutcome in any order and redelivered, against an independent model of the
// whole row: nothing before the authorization is accepted, a redelivered authorization updates the
// facts but never the state, the first terminal fact wins, the tracking numbers are a capped,
// duplicate-free list in arrival order, every instant is UTC, a refused event returns the zero row
// with the documented error, and only an AUTHORIZED advice is pollable.
func TestReturnAdviceModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runAdviceModel(t, nil) })
}

// TestReturnAdviceModelPropCoverage: the generator reaches every state and every outcome.
func TestReturnAdviceModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	rapid.Check(t, func(t *rapid.T) { runAdviceModel(t, cov) })
	cov.require(t, []string{
		"ok:authorize:first", "ok:authorize:redeliver", "refused:authorize",
		"ok:label", "noop:label:dup", "refused:label:cap", "refused:label:invalid", "refused:label:unseen",
		"ok:cancel", "refused:cancel:unseen", "ok:outcome", "refused:outcome",
		"ok:check", "refused:check:owner", "refused:check:state",
	}, "state:", "state:"+string(StateAuthorized), "state:"+string(StateCancelled), "state:"+string(StateOutcomeRecorded))
}
