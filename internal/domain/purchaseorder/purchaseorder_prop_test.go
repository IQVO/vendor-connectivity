package purchaseorder

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

var propT0 = time.Date(2026, 10, 22, 13, 0, 0, 0, time.UTC)

// poModel is the oracle of a PurchaseOrder: the state, the version and the side data the lifecycle
// documents (ADR 0002), advanced by rules written from the state diagram in purchaseorder.go, not
// by calling the code under test.
type poModel struct {
	st      State
	ver     int64
	accept  bool // the decision of the acknowledgement held while ACK_PROCESSING / after
	pending bool // a cancel request held while ACK_PROCESSING
	refused bool // cancelRefusedAt is set
	labels  map[int]Label
	lines   []int // ordered quantity per line
	ackBy   time.Time
}

type poHarness struct {
	p *PurchaseOrder
	m *poModel
}

// poIssue draws a purchase order with 1..4 lines, a window of 1..24h and a handling time.
func poIssue(t *rapid.T) *poHarness {
	nLines := rapid.IntRange(1, 4).Draw(t, "lines")
	nl := make([]NewLine, nLines)
	qty := make([]int, nLines)
	for i := range nl {
		qty[i] = rapid.IntRange(1, 50).Draw(t, "qty")
		nl[i] = NewLine{ListingID: fmt.Sprintf("lst-%d", i), Quantity: qty[i]}
	}
	window := time.Duration(rapid.IntRange(1, 24).Draw(t, "windowH")) * time.Hour
	handling := time.Duration(rapid.IntRange(0, 600).Draw(t, "handlingMin")) * time.Minute
	shipBy := propT0.Add(time.Duration(rapid.IntRange(60, 3000).Draw(t, "shipByMin")) * time.Minute)
	p, _, err := Issue(NewOrder{
		AssignmentID: "asg-1", ReleaseNo: 1, VendorID: "V-1", NodeID: "n-1", OrderID: "ord-1", GroupNo: 1, Tier: NextDay,
		RequiredShipBy: shipBy, Lines: nl, AckWindow: window, HandlingTime: handling,
	}, propT0)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	ackBy := propT0.Add(window)
	if s := shipBy.Add(-handling); s.Before(ackBy) {
		ackBy = s
	}
	return &poHarness{p: p, m: &poModel{st: Issued, ver: 1, labels: map[int]Label{}, lines: qty, ackBy: ackBy}}
}

func wantIs(t *rapid.T, what string, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("%s: got %v, want %v", what, err, target)
	}
}

func wantOK(t *rapid.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: unexpected error %v", what, err)
	}
}

// bump records that the command changed the order: exactly one version step.
func (h *poHarness) bump() { h.m.ver++ }

// --- acknowledgement ---------------------------------------------------------------------------

type ackDraw struct {
	in      AckInput
	covers  bool // the lines name every ordered line once at its ordered quantity
	decOK   bool // decision/reason/transaction id are a valid combination
	accepts bool
}

func (h *poHarness) drawAck(t *rapid.T) ackDraw {
	d := ackDraw{covers: true, decOK: true}
	lines := make([]AckLine, len(h.m.lines))
	for i, q := range h.m.lines {
		lines[i] = AckLine{LineNo: i + 1, Quantity: q}
	}
	switch rapid.IntRange(0, 5).Draw(t, "coverage") {
	case 0: // one line short
		lines, d.covers = lines[:len(lines)-1], false
	case 1: // a wrong quantity
		lines[0].Quantity++
		d.covers = false
	case 2: // a duplicated line number with the right count
		if len(lines) > 1 {
			lines[1].LineNo = 1
			d.covers = false
		}
	case 3: // a line past the end
		lines[0].LineNo = len(lines) + 1
		d.covers = false
	}
	d.in.Lines = lines
	d.in.TransactionID = rapid.SampledFrom([]string{"tx-1", "tx-2", "tx-1", "tx-1", "bad id", ""}).Draw(t, "tx")
	d.decOK = d.in.TransactionID == "tx-1" || d.in.TransactionID == "tx-2"
	switch rapid.IntRange(0, 4).Draw(t, "decision") {
	case 0, 1:
		d.in.Decision, d.accepts = Accept, true
	case 2:
		d.in.Decision, d.in.ReasonCode = Reject, rapid.SampledFrom([]RejectReason{OutOfStock, UnknownListing, CannotMeetShipBy, Discontinued}).Draw(t, "reason")
	case 3: // a reject without a valid reason, or an accept carrying one
		d.in.Decision, d.in.ReasonCode = Reject, rapid.SampledFrom([]RejectReason{"", "NOPE"}).Draw(t, "badReason")
		d.decOK = false
	default:
		d.in.Decision, d.in.ReasonCode, d.accepts = Accept, OutOfStock, true
		d.decOK = false
	}
	return d
}

func (h *poHarness) ackNow(t *rapid.T) time.Time {
	by := h.m.ackBy
	return rapid.SampledFrom([]time.Time{by, by.Add(time.Nanosecond), by.Add(-time.Nanosecond), by.Add(-time.Hour), by.Add(time.Hour)}).Draw(t, "ackAt")
}

func (h *poHarness) ack(t *rapid.T) {
	d := h.drawAck(t)
	now := h.ackNow(t)
	_, err := h.p.SubmitAcknowledgement(d.in, now)
	m := h.m
	switch {
	case m.st == Cancelled:
		wantIs(t, "ack on CANCELLED", err, shared.ErrIllegalTransition)
	case m.st == Expired || (m.st == Issued && now.After(m.ackBy)):
		wantIs(t, "ack past ackBy", err, ErrAckWindowClosed)
	case m.st != Issued:
		wantIs(t, "ack on "+string(m.st), err, ErrAlreadyAcknowledged)
	case !d.covers:
		wantIs(t, "partial ack", err, ErrPartialAcknowledgement)
	case !d.decOK:
		wantIs(t, "invalid decision", err, shared.ErrValidation)
	default:
		wantOK(t, "ack", err)
		m.st, m.accept = AckProcessing, d.accepts
		h.bump()
	}
}

func (h *poHarness) ackOutcome(t *rapid.T) {
	success := rapid.Bool().Draw(t, "success")
	evs, err := h.p.ApplyAckOutcome(success, propT0.Add(time.Hour))
	m := h.m
	if m.st != AckProcessing {
		wantIs(t, "ack outcome outside ACK_PROCESSING", err, shared.ErrIllegalTransition)
		return
	}
	wantOK(t, "ack outcome", err)
	want := 0
	switch {
	case !success:
		m.st = Issued
	case m.accept:
		m.st, want = Accepted, 1
	default:
		m.st, want = Rejected, 1
	}
	if m.pending { // the held cancel request is answered in the same command
		switch m.st {
		case Accepted:
			m.refused, want = true, want+1
		case Issued:
			m.st, want = Cancelled, want+1
		}
		m.pending = false
	}
	if len(evs) != want {
		t.Fatalf("ack outcome raised %d events, want %d (state now %s)", len(evs), want, m.st)
	}
	h.bump()
}

// --- cancel / expire ---------------------------------------------------------------------------

func (h *poHarness) cancel(t *rapid.T) {
	reason := rapid.SampledFrom([]string{"customer changed mind", " padded", "", "x"}).Draw(t, "reason")
	valid := reason == "customer changed mind" || reason == "x"
	evs, err := h.p.Cancel(reason, propT0.Add(time.Hour))
	m := h.m
	switch {
	case m.st == Expired || m.st == Cancelled:
		wantIs(t, "cancel on "+string(m.st), err, shared.ErrIllegalTransition)
	case m.st != Issued:
		wantIs(t, "cancel on "+string(m.st), err, ErrCancelAfterAcknowledgement)
	case !valid:
		wantIs(t, "cancel with a bad reason", err, shared.ErrValidation)
	default:
		wantOK(t, "cancel", err)
		if len(evs) != 1 {
			t.Fatalf("cancel raised %d events", len(evs))
		}
		m.st = Cancelled
		h.bump()
	}
}

func (h *poHarness) expire(t *rapid.T) {
	now := h.ackNow(t)
	evs, err := h.p.Expire(now)
	m := h.m
	if m.st != Issued || !now.After(m.ackBy) {
		wantIs(t, "expire", err, shared.ErrIllegalTransition)
		return
	}
	wantOK(t, "expire", err)
	if len(evs) != 1 {
		t.Fatalf("expire raised %d events", len(evs))
	}
	m.st = Expired
	h.bump()
}

func (h *poHarness) deferCancel(t *rapid.T) {
	reason := rapid.SampledFrom([]string{"withdrawn", "", " x"}).Draw(t, "reason")
	changed, err := h.p.DeferCancel(reason, propT0.Add(time.Hour))
	m := h.m
	switch {
	case m.st != AckProcessing:
		wantIs(t, "defer on "+string(m.st), err, shared.ErrIllegalTransition)
	case m.pending:
		wantOK(t, "second defer", err)
		if changed {
			t.Fatal("a cancel request already pending changed the order again")
		}
	case reason != "withdrawn":
		wantIs(t, "defer with a bad reason", err, shared.ErrValidation)
	default:
		wantOK(t, "defer", err)
		if !changed {
			t.Fatal("a new cancel request reported no change")
		}
		m.pending = true
		h.bump()
	}
}

func (h *poHarness) refuseCancel(t *rapid.T) {
	evs, err := h.p.RefuseCancel(propT0.Add(time.Hour))
	m := h.m
	switch m.st {
	case Accepted, ShipmentProcessing, Shipped:
		wantOK(t, "refuse", err)
		if m.refused {
			if len(evs) != 0 {
				t.Fatal("a second refusal raised an event")
			}
			return
		}
		if len(evs) != 1 {
			t.Fatalf("refusal raised %d events", len(evs))
		}
		m.refused = true
		h.bump()
	default:
		wantIs(t, "refuse on "+string(m.st), err, shared.ErrIllegalTransition)
	}
}

// --- labels ------------------------------------------------------------------------------------

func (h *poHarness) labelStateErr(t *rapid.T, what string, err error) bool {
	switch h.m.st {
	case Accepted:
		return false
	case Issued, AckProcessing:
		wantIs(t, what, err, ErrLabelBeforeAcceptance)
	default:
		wantIs(t, what, err, shared.ErrIllegalTransition)
	}
	return true
}

func (h *poHarness) addLabels(t *rapid.T) {
	n := rapid.IntRange(1, 3).Draw(t, "n")
	in := make([]Label, n)
	for i := range in {
		no := rapid.IntRange(1, 4).Draw(t, "pkg")
		in[i] = Label{PackageNo: no, LabelRef: fmt.Sprintf("L-%d", no), TrackingNumber: fmt.Sprintf("T-%d", rapid.IntRange(1, 4).Draw(t, "trk")), Carrier: "CAR"}
		if rapid.IntRange(0, 9).Draw(t, "blank") == 0 {
			in[i].Carrier = ""
		}
	}
	err := h.p.AddLabels(in)
	if h.labelStateErr(t, "add labels", err) {
		return
	}
	next := map[int]Label{}
	for k, v := range h.m.labels {
		next[k] = v
	}
	bad := false
	for _, l := range in {
		bad = bad || !h.modelAddLabel(next, l)
	}
	if bad {
		wantIs(t, "add labels (invalid or clashing)", err, shared.ErrValidation)
		return
	}
	wantOK(t, "add labels", err)
	if len(next) != len(h.m.labels) {
		h.m.labels = next
		h.bump()
	}
}

// modelAddLabel applies one label to next; false when the label is invalid or clashes.
func (h *poHarness) modelAddLabel(next map[int]Label, l Label) bool {
	if l.Carrier == "" {
		return false
	}
	for _, e := range next {
		if e == l {
			return true
		}
		if e.PackageNo == l.PackageNo || e.TrackingNumber == l.TrackingNumber {
			return false
		}
	}
	next[l.PackageNo] = l
	return true
}

func (h *poHarness) labelPlan(t *rapid.T) {
	nos := rapid.SliceOfNDistinct(rapid.IntRange(1, 6), 1, 4, func(i int) int { return i }).Draw(t, "pkgs")
	if rapid.IntRange(0, 9).Draw(t, "invalid") == 0 {
		nos = []int{}
	}
	have, missing, err := h.p.LabelPlan(nos)
	m := h.m
	if len(nos) == 0 {
		wantIs(t, "label plan of nothing", err, shared.ErrValidation)
		return
	}
	var wantMissing []int
	for _, n := range nos {
		if _, ok := m.labels[n]; !ok {
			wantMissing = append(wantMissing, n)
		}
	}
	if len(wantMissing) == 0 && (m.st == ShipmentProcessing || m.st == Shipped) {
		wantOK(t, "re-request of held labels", err)
	} else if h.labelStateErr(t, "label plan", err) {
		return
	}
	if !reflect.DeepEqual(missing, wantMissing) {
		t.Fatalf("missing = %v, want %v", missing, wantMissing)
	}
	if len(have)+len(missing) != len(nos) {
		t.Fatalf("have %d + missing %d != requested %d", len(have), len(missing), len(nos))
	}
	for i, l := range have {
		if m.labels[l.PackageNo] != l || (i > 0 && have[i-1].PackageNo >= l.PackageNo) {
			t.Fatalf("have = %v: not the held labels, ascending", have)
		}
	}
}

// --- shipment ----------------------------------------------------------------------------------

func (h *poHarness) ship(t *rapid.T) {
	var tracks []string
	for _, l := range h.m.labels {
		tracks = append(tracks, l.TrackingNumber)
	}
	exact := true
	switch rapid.IntRange(0, 4).Draw(t, "tracking") {
	case 0:
		tracks, exact = nil, len(h.m.labels) == 0
	case 1:
		tracks, exact = append(tracks, "T-EXTRA"), false
	case 2:
		if len(tracks) > 0 {
			tracks, exact = append(tracks, tracks[0]), false // a repeated number
		}
	}
	tx := rapid.SampledFrom([]string{"tx-9", "tx-9", ""}).Draw(t, "tx")
	at := rapid.SampledFrom([]time.Time{propT0.Add(2 * time.Hour), propT0.Add(2 * time.Hour), {}}).Draw(t, "shippedAt")
	_, err := h.p.SubmitShipmentConfirmation(ShipInput{TrackingNumbers: tracks, ShippedAt: at, TransactionID: tx})
	m := h.m
	switch {
	case m.st == Issued || m.st == AckProcessing:
		wantIs(t, "ship before acceptance", err, ErrConfirmWithoutLabel)
	case m.st != Accepted:
		wantIs(t, "ship on "+string(m.st), err, shared.ErrIllegalTransition)
	case tx == "" || at.IsZero():
		wantIs(t, "ship without transaction id / time", err, shared.ErrValidation)
	case !exact || len(m.labels) == 0:
		wantIs(t, "ship not matching the labels", err, ErrConfirmWithoutLabel)
	default:
		wantOK(t, "ship", err)
		m.st = ShipmentProcessing
		h.bump()
	}
}

func (h *poHarness) shipOutcome(t *rapid.T) {
	success := rapid.Bool().Draw(t, "success")
	evs, err := h.p.ApplyShipmentOutcome(success, propT0.Add(3*time.Hour))
	m := h.m
	if m.st != ShipmentProcessing {
		wantIs(t, "shipment outcome outside SHIPMENT_PROCESSING", err, shared.ErrIllegalTransition)
		return
	}
	wantOK(t, "shipment outcome", err)
	if success != (len(evs) == 1) {
		t.Fatalf("success=%v raised %d events", success, len(evs))
	}
	m.st = Accepted
	if success {
		m.st = Shipped
	}
	h.bump()
}

// --- invariants --------------------------------------------------------------------------------

// check runs after every action: the order matches the model and still satisfies every invariant
// Restore enforces, so whatever a command did, the persisted form loads back unchanged.
func (h *poHarness) check(t *rapid.T) {
	p, m := h.p, h.m
	if p.State() != m.st || p.Version() != m.ver || p.CancelRequestPending() != m.pending || len(p.Labels()) != len(m.labels) {
		t.Fatalf("order is %s v%d pending=%v labels=%d; model %s v%d pending=%v labels=%d",
			p.State(), p.Version(), p.CancelRequestPending(), len(p.Labels()), m.st, m.ver, m.pending, len(m.labels))
	}
	if p.CancelRefusedAt().IsZero() == m.refused {
		t.Fatalf("cancelRefusedAt zero=%v, model refused=%v", p.CancelRefusedAt().IsZero(), m.refused)
	}
	snap := p.Snapshot()
	back, err := Restore(snap)
	if err != nil {
		t.Fatalf("a reachable state does not Restore: %v (snapshot %+v)", err, snap)
	}
	if !reflect.DeepEqual(back.Snapshot(), snap) {
		t.Fatalf("Restore(Snapshot()) differs:\n got %+v\nwant %+v", back.Snapshot(), snap)
	}
}

// TestPurchaseOrderLifecycleProp drives one purchase order through random acknowledgement, cancel,
// expiry, label and shipment commands and checks every outcome (which error, which events, which
// state, one version step per change) against an independent model, and that every reachable state
// round-trips through Snapshot/Restore.
func TestPurchaseOrderLifecycleProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		h := poIssue(t)
		t.Repeat(map[string]func(*rapid.T){
			"ack": h.ack, "ackOutcome": h.ackOutcome, "cancel": h.cancel, "expire": h.expire,
			"deferCancel": h.deferCancel, "refuseCancel": h.refuseCancel,
			"addLabels": h.addLabels, "labelPlan": h.labelPlan,
			"ship": h.ship, "shipOutcome": h.shipOutcome,
			"": h.check,
		})
	})
}

// TestComputeAckByProp: ackBy is the earlier of issuedAt+window and requiredShipBy-handling, in UTC.
func TestComputeAckByProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		issued := time.Unix(rapid.Int64Range(0, 4_000_000_000).Draw(t, "issued"), 0)
		window := time.Duration(rapid.Int64Range(1, 24*60).Draw(t, "windowMin")) * time.Minute
		shipBy := issued.Add(time.Duration(rapid.Int64Range(-600, 6000).Draw(t, "shipByMin")) * time.Minute)
		handling := time.Duration(rapid.Int64Range(0, 600).Draw(t, "handlingMin")) * time.Minute
		got := ComputeAckBy(issued, window, shipBy, handling)
		byWindow, byShip := issued.Add(window), shipBy.Add(-handling)
		if got.After(byWindow) || got.After(byShip) {
			t.Fatalf("ackBy %v is later than a bound (%v, %v)", got, byWindow, byShip)
		}
		if !got.Equal(byWindow) && !got.Equal(byShip) {
			t.Fatalf("ackBy %v is neither bound (%v, %v)", got, byWindow, byShip)
		}
		if got.Location() != time.UTC {
			t.Fatalf("ackBy is not UTC: %v", got.Location())
		}
	})
}

// TestNumberForProp: the poNumber is deterministic in (assignmentId, releaseNo) and separates releases.
func TestNumberForProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a := rapid.StringMatching(`[a-z0-9-]{1,12}`).Draw(t, "assignment")
		r := rapid.IntRange(1, MaxReleaseNo-1).Draw(t, "release")
		n := NumberFor(a, r)
		if n != NumberFor(a, r) || len(n) != len("PO-")+16 {
			t.Fatalf("NumberFor(%q, %d) = %q is not stable or not PO-<16 hex>", a, r, n)
		}
		if n == NumberFor(a, r+1) {
			t.Fatalf("releases %d and %d of %q share poNumber %q", r, r+1, a, n)
		}
	})
}
