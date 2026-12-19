package purchaseorder

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

var (
	propT0   = time.Date(2026, 10, 22, 13, 0, 0, 0, time.UTC)
	propZone = time.FixedZone("BRT", -3*60*60)
)

// propNumber is assumption A1 written out: PO- and the first 16 hex digits of
// sha256("<assignmentId>:<releaseNo>").
func propNumber(assignmentID string, releaseNo int) Number {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s:%d", assignmentID, releaseNo))
	return Number("PO-" + hex.EncodeToString(sum[:])[:16])
}

// poModel is the oracle of a PurchaseOrder, advanced by rules written from the state diagram and
// the command docs (ADR 0002, ADR 0017), never by calling the code under test. It holds every field
// a snapshot shows, so a refused command that changes anything is caught by the check.
type poModel struct {
	st          State
	ver         int64
	lines       []Line
	shipBy      time.Time
	ackBy       time.Time
	ack         *Ack
	pending     *CancelRequest
	refusedAt   time.Time
	labels      map[int]Label
	shipment    *Shipment
	cancelWhy   string
	cancelledAt time.Time
}

type poHarness struct {
	p   *PurchaseOrder
	m   *poModel
	cov *modelCoverage
}

// want is the snapshot the model predicts.
func (h *poHarness) want() Snapshot {
	m := h.m
	s := Snapshot{Number: propNumber("asg-1", 1), VendorID: "V-1", NodeID: "n-1", AssignmentID: "asg-1", OrderID: "ord-1", GroupNo: 1, Tier: NextDay,
		ReleaseNo: 1, IssuedAt: propT0, RequiredShipBy: m.shipBy, AckBy: m.ackBy, Lines: slices.Clone(m.lines), State: m.st,
		CancelReason: m.cancelWhy, CancelledAt: m.cancelledAt, CancelRefusedAt: m.refusedAt, Version: m.ver}
	for _, no := range slices.Sorted(maps.Keys(m.labels)) {
		s.Labels = append(s.Labels, m.labels[no])
	}
	if m.ack != nil {
		a := *m.ack
		s.Ack = &a
	}
	if m.pending != nil {
		r := *m.pending
		s.CancelRequest = &r
	}
	if m.shipment != nil {
		sh := *m.shipment
		sh.TrackingNumbers = slices.Clone(sh.TrackingNumbers)
		s.Shipment = &sh
	}
	return s
}

// header is the event header of the command that just bumped the model version.
func (h *poHarness) header(now time.Time) shared.Header {
	return shared.Header{Version: h.m.ver, At: now.UTC()}
}

func (h *poHarness) number() Number { return propNumber("asg-1", 1) }

// expect checks a command's error and events against the model's prediction.
func (h *poHarness) expect(t *rapid.T, what string, err, want error, evs, wantEvs []shared.Event) {
	t.Helper()
	switch {
	case want != nil && !errors.Is(err, want):
		t.Fatalf("%s in %s: err = %v, want %v", what, h.m.st, err, want)
	case want == nil && err != nil:
		t.Fatalf("%s in %s: unexpected error %v", what, h.m.st, err)
	}
	if !reflect.DeepEqual(evs, wantEvs) {
		t.Fatalf("%s: events\n got %+v\nwant %+v", what, evs, wantEvs)
	}
}

// at draws an instant around base, in UTC or in a non-UTC zone.
func at(t *rapid.T, base time.Time) time.Time {
	if rapid.Bool().Draw(t, "zoned") {
		return base.In(propZone)
	}
	return base
}

// poIssue draws a purchase order with 1..4 lines, a window of 1..24h and a handling time, and
// checks PurchaseOrderIssued.
func poIssue(t *rapid.T, cov *modelCoverage) *poHarness {
	nLines := rapid.IntRange(1, 4).Draw(t, "lines")
	nl := make([]NewLine, nLines)
	lines := make([]Line, nLines)
	for i := range nl {
		q := rapid.SampledFrom([]int{1, 2, 50, MaxQuantity}).Draw(t, "qty")
		owner := rapid.SampledFrom([]string{"", "seller-1"}).Draw(t, "owner")
		nl[i] = NewLine{ListingID: fmt.Sprintf("lst-%d", i), Quantity: q, OwnerRef: owner}
		lines[i] = Line{LineNo: i + 1, ListingID: nl[i].ListingID, Quantity: q, OwnerRef: owner}
	}
	window := time.Duration(rapid.IntRange(1, 24).Draw(t, "windowH")) * time.Hour
	handling := time.Duration(rapid.IntRange(0, 600).Draw(t, "handlingMin")) * time.Minute
	shipBy := propT0.Add(time.Duration(rapid.IntRange(60, 3000).Draw(t, "shipByMin")) * time.Minute)
	p, evs, err := Issue(NewOrder{
		AssignmentID: "asg-1", ReleaseNo: 1, VendorID: "V-1", NodeID: "n-1", OrderID: "ord-1", GroupNo: 1, Tier: NextDay,
		RequiredShipBy: shipBy.In(propZone), Lines: nl, AckWindow: window, HandlingTime: handling,
	}, at(t, propT0))
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	ackBy := propT0.Add(window)
	if s := shipBy.Add(-handling); s.Before(ackBy) {
		ackBy = s
	}
	h := &poHarness{p: p, cov: cov, m: &poModel{st: Issued, ver: 1, lines: lines, shipBy: shipBy, ackBy: ackBy, labels: map[int]Label{}}}
	want := []shared.Event{PurchaseOrderIssued{Header: shared.Header{Version: 1, At: propT0}, PONumber: h.number(), VendorID: "V-1", NodeID: "n-1",
		AssignmentID: "asg-1", ReleaseNo: 1, RequiredShipBy: shipBy, AckBy: ackBy, Lines: lines}}
	if !reflect.DeepEqual(evs, want) {
		t.Fatalf("issue events\n got %+v\nwant %+v", evs, want)
	}
	return h
}

// check runs after every action: the order matches the model field by field, and every reachable
// state loads back from its snapshot (with every instant re-zoned) to the same UTC snapshot.
func (h *poHarness) check(t *rapid.T) {
	got, want := h.p.Snapshot(), h.want()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order differs from the model:\n got %+v\nwant %+v", got, want)
	}
	if h.p.State() != want.State || h.p.Version() != want.Version || h.p.CancelRequestPending() != (want.CancelRequest != nil) ||
		!h.p.CancelRefusedAt().Equal(want.CancelRefusedAt) || h.p.CancelReason() != want.CancelReason || h.p.Number() != want.Number {
		t.Fatalf("getters disagree with the snapshot %+v", want)
	}
	back, err := Restore(rezone(got))
	if err != nil {
		t.Fatalf("a reachable state does not Restore: %v (snapshot %+v)", err, got)
	}
	if !reflect.DeepEqual(back.Snapshot(), got) {
		t.Fatalf("Restore(Snapshot()) differs:\n got %+v\nwant %+v", back.Snapshot(), got)
	}
}

// rezone returns s with every non-zero instant moved to a non-UTC zone.
func rezone(s Snapshot) Snapshot {
	z := func(t time.Time) time.Time {
		if t.IsZero() {
			return t
		}
		return t.In(propZone)
	}
	s.IssuedAt, s.RequiredShipBy, s.AckBy, s.CancelledAt, s.CancelRefusedAt = z(s.IssuedAt), z(s.RequiredShipBy), z(s.AckBy), z(s.CancelledAt), z(s.CancelRefusedAt)
	if s.CancelRequest != nil {
		r := *s.CancelRequest
		r.At = z(r.At)
		s.CancelRequest = &r
	}
	if s.Shipment != nil {
		sh := *s.Shipment
		sh.ShippedAt = z(sh.ShippedAt)
		s.Shipment = &sh
	}
	return s
}

// restore replaces the order by the one loaded from its re-zoned snapshot.
func (h *poHarness) restore(t *rapid.T) {
	back, err := Restore(rezone(h.p.Snapshot()))
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	h.p = back
}

func (h *poHarness) state() string {
	if h.m.pending != nil {
		return "ACK_PROCESSING+pending"
	}
	return string(h.m.st)
}

func runPOModel(t *rapid.T, cov *modelCoverage) {
	h := poIssue(t, cov)
	cov.repeat(t, map[string]func(*rapid.T){
		"ack": h.ack, "ackOutcome": h.ackOutcome, "cancel": h.cancel, "expire": h.expire,
		"deferCancel": h.deferCancel, "refuseCancel": h.refuseCancel,
		"addLabels": h.addLabels, "labelPlan": h.labelPlan,
		"ship": h.ship, "shipOutcome": h.shipOutcome, "restore": h.restore,
		// advance runs the real next legal command of the happy path (same postconditions), weighted
		// three times so the deep states (SHIPMENT_PROCESSING, SHIPPED, an answered deferred cancel)
		// are reached at rapid's default 100 checks.
		"advance": h.advance, "advance2": h.advance, "advance3": h.advance,
	}, h.check, h.state)
}

// TestPurchaseOrderModelProp drives one purchase order through random acknowledgement, cancel,
// deferred cancel, refusal, expiry, label, shipment and Restore commands, legal and illegal, and
// checks every outcome against an independent model: the error (errors.Is), every event field by
// field (version, instant in UTC, ids, reason, tracking numbers), the whole snapshot after every
// command (so a refused command provably changes nothing), one version step per change, and that
// every reachable state round-trips through Snapshot/Restore.
func TestPurchaseOrderModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runPOModel(t, nil) })
}

// TestPurchaseOrderModelPropCoverage: the generator reaches all eight states and every outcome of
// every command. Three rapid.Check runs are pooled: the ISSUED-to-SHIPPED path is five commands deep.
func TestPurchaseOrderModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	for range 3 {
		rapid.Check(t, func(t *rapid.T) { runPOModel(t, cov) })
	}
	cov.require(t, poOutcomes, string(Issued), string(AckProcessing), string(Accepted), string(Rejected), string(Expired),
		string(ShipmentProcessing), string(Shipped), string(Cancelled), "ACK_PROCESSING+pending")
}
