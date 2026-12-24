package purchaseorder

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

// poOutcomes is every outcome the coverage twin requires.
var poOutcomes = []string{
	"ok:ack", "refused:ack:cancelled", "refused:ack:window", "refused:ack:already", "refused:ack:partial", "refused:ack:decision",
	"ok:ackOutcome:failed", "ok:ackOutcome:accepted", "ok:ackOutcome:rejected", "refused:ackOutcome",
	"pending:refused", "pending:cancelled", "pending:dropped",
	"ok:cancel", "refused:cancel:reason", "refused:cancel:state", "refused:cancel:acknowledged",
	"ok:expire", "refused:expire:state", "refused:expire:early",
	"ok:defer", "noop:defer", "refused:defer:state", "refused:defer:reason",
	"ok:refuse", "noop:refuse", "refused:refuse",
	"ok:addLabels", "noop:addLabels", "refused:addLabels:early", "refused:addLabels:state", "refused:addLabels:invalid", "refused:addLabels:clash",
	"ok:labelPlan", "ok:labelPlan:held", "refused:labelPlan:invalid", "refused:labelPlan:early", "refused:labelPlan:state",
	"ok:ship", "refused:ship:early", "refused:ship:state", "refused:ship:input", "refused:ship:labels",
	"ok:shipOutcome:shipped", "ok:shipOutcome:failed", "refused:shipOutcome",
}

func (h *poHarness) later(t *rapid.T) time.Time {
	return at(t, propT0.Add(time.Duration(rapid.IntRange(0, 600).Draw(t, "min"))*time.Minute))
}

// --- acknowledgement ---------------------------------------------------------------------------

type ackDraw struct {
	in     AckInput
	covers bool // the lines name every ordered line once at its ordered quantity
	decOK  bool // decision, reason and transaction id are a valid combination
}

func (h *poHarness) fullAck() []AckLine {
	lines := make([]AckLine, len(h.m.lines))
	for i, l := range h.m.lines {
		lines[i] = AckLine{LineNo: i + 1, Quantity: l.Quantity}
	}
	return lines
}

func (h *poHarness) drawAck(t *rapid.T) ackDraw {
	d := ackDraw{covers: true, decOK: true}
	lines := h.fullAck()
	switch rapid.IntRange(0, 6).Draw(t, "coverage") {
	case 0: // one line short
		lines, d.covers = lines[:len(lines)-1], false
	case 1: // a wrong quantity
		lines[0].Quantity--
		d.covers = false
	case 2: // a duplicated line number with the right count
		if len(lines) > 1 {
			lines[1].LineNo = 1
			d.covers = false
		}
	case 3: // a line past the end, or line 0
		lines[0].LineNo = rapid.SampledFrom([]int{0, len(lines) + 1}).Draw(t, "lineNo")
		d.covers = false
	}
	lines = rapid.Permutation(lines).Draw(t, "order") // the order of the lines does not matter
	d.in.Lines = lines
	d.in.TransactionID = rapid.SampledFrom([]string{"tx-1", "tx-2", "tx-1", "tx-1", "bad id", ""}).Draw(t, "tx")
	d.decOK = d.in.TransactionID == "tx-1" || d.in.TransactionID == "tx-2"
	switch rapid.IntRange(0, 4).Draw(t, "decision") {
	case 0, 1:
		d.in.Decision = Accept
	case 2:
		d.in.Decision, d.in.ReasonCode = Reject, rapid.SampledFrom([]RejectReason{OutOfStock, UnknownListing, CannotMeetShipBy, Discontinued}).Draw(t, "reason")
	case 3: // a reject without a valid reason, or no decision at all
		d.in.Decision, d.in.ReasonCode = rapid.SampledFrom([]Decision{Reject, Reject, "MAYBE"}).Draw(t, "badDecision"), rapid.SampledFrom([]RejectReason{"", "NOPE"}).Draw(t, "badReason")
		d.decOK = false
	default: // an accept carrying a reason
		d.in.Decision, d.in.ReasonCode = Accept, OutOfStock
		d.decOK = false
	}
	return d
}

func (h *poHarness) ackNow(t *rapid.T) time.Time {
	by := h.m.ackBy
	return at(t, rapid.SampledFrom([]time.Time{by, by.Add(time.Nanosecond), by.Add(-time.Nanosecond), by.Add(-time.Hour), by.Add(time.Hour)}).Draw(t, "ackAt"))
}

func (h *poHarness) ack(t *rapid.T) { h.applyAck(t, h.drawAck(t), h.ackNow(t)) }

func (h *poHarness) predictAck(d ackDraw, now time.Time) (string, error) {
	m := h.m
	switch {
	case m.st == Cancelled:
		return "refused:ack:cancelled", shared.ErrIllegalTransition
	case m.st == Expired || (m.st == Issued && now.After(m.ackBy)):
		return "refused:ack:window", ErrAckWindowClosed
	case m.st != Issued:
		return "refused:ack:already", ErrAlreadyAcknowledged
	case !d.covers:
		return "refused:ack:partial", ErrPartialAcknowledgement
	case !d.decOK:
		return "refused:ack:decision", shared.ErrValidation
	}
	return "ok:ack", nil
}

func (h *poHarness) applyAck(t *rapid.T, d ackDraw, now time.Time) {
	evs, err := h.p.SubmitAcknowledgement(d.in, now)
	label, want := h.predictAck(d, now)
	h.cov.ran(label)
	if want == nil {
		h.m.st, h.m.ack = AckProcessing, &Ack{Decision: d.in.Decision, ReasonCode: d.in.ReasonCode, TransactionID: d.in.TransactionID}
		h.m.ver++
	}
	h.expect(t, "ack", err, want, evs, nil)
}

func (h *poHarness) ackOutcome(t *rapid.T) {
	h.applyAckOutcome(t, rapid.Bool().Draw(t, "success"), h.later(t))
}

func (h *poHarness) applyAckOutcome(t *rapid.T, success bool, now time.Time) {
	evs, err := h.p.ApplyAckOutcome(success, now)
	m := h.m
	if m.st != AckProcessing {
		h.cov.ran("refused:ackOutcome")
		h.expect(t, "ack outcome", err, shared.ErrIllegalTransition, evs, nil)
		return
	}
	m.ver++
	hd := h.header(now)
	var want []shared.Event
	switch {
	case !success:
		h.cov.ran("ok:ackOutcome:failed")
		m.st, m.ack = Issued, nil
	case m.ack.Decision == Accept:
		h.cov.ran("ok:ackOutcome:accepted")
		m.st = Accepted
		want = append(want, PurchaseOrderAccepted{Header: hd, PONumber: h.number(), AssignmentID: "asg-1", ReleaseNo: 1, NodeID: "n-1",
			AcceptedAt: now.UTC(), TransactionID: m.ack.TransactionID})
	default:
		h.cov.ran("ok:ackOutcome:rejected")
		m.st = Rejected
		want = append(want, PurchaseOrderRejected{Header: hd, PONumber: h.number(), AssignmentID: "asg-1", ReleaseNo: 1, NodeID: "n-1",
			ReasonCode: m.ack.ReasonCode, RejectedAt: now.UTC()})
	}
	want = append(want, h.answerPending(now)...)
	h.expect(t, "ack outcome", err, nil, evs, want)
}

// answerPending answers the deferred cancel request in the same command (ADR 0017): ACCEPTED
// refuses it, ISSUED (the ack failed) cancels the order, REJECTED drops it.
func (h *poHarness) answerPending(now time.Time) []shared.Event {
	m := h.m
	r := m.pending
	if r == nil {
		return nil
	}
	m.pending = nil
	hd := h.header(now)
	switch m.st {
	case Accepted:
		h.cov.ran("pending:refused")
		m.refusedAt = now.UTC()
		return []shared.Event{PurchaseOrderCancelRefused{Header: hd, PONumber: h.number(), AssignmentID: "asg-1", ReleaseNo: 1,
			State: Accepted, ReasonCode: CancelAfterAcknowledgement}}
	case Issued:
		h.cov.ran("pending:cancelled")
		m.st, m.cancelWhy, m.cancelledAt = Cancelled, r.Reason, now.UTC()
		return []shared.Event{PurchaseOrderCancelled{Header: hd, PONumber: h.number(), AssignmentID: "asg-1", ReleaseNo: 1, Reason: r.Reason}}
	}
	h.cov.ran("pending:dropped")
	return nil
}

// --- cancel / expire / defer / refuse ----------------------------------------------------------

func drawCancelReason(t *rapid.T) (string, bool) {
	switch rapid.IntRange(0, 5).Draw(t, "reasonKind") {
	case 0:
		return strings.Repeat("r", MaxReason), true
	case 1:
		return strings.Repeat("r", MaxReason+1), false
	case 2:
		return rapid.SampledFrom([]string{"", " padded", "a\x01b"}).Draw(t, "badReason"), false
	default:
		return rapid.SampledFrom([]string{"customer changed mind", "x"}).Draw(t, "reason"), true
	}
}

func (h *poHarness) cancel(t *rapid.T) {
	reason, valid := drawCancelReason(t)
	now := h.later(t)
	evs, err := h.p.Cancel(reason, now)
	m := h.m
	var want error
	switch {
	case m.st == Expired || m.st == Cancelled:
		h.cov.ran("refused:cancel:state")
		want = shared.ErrIllegalTransition
	case m.st != Issued:
		h.cov.ran("refused:cancel:acknowledged")
		want = ErrCancelAfterAcknowledgement
	case !valid:
		h.cov.ran("refused:cancel:reason")
		want = shared.ErrValidation
	}
	if want != nil {
		h.expect(t, "cancel", err, want, evs, nil)
		return
	}
	h.cov.ran("ok:cancel")
	m.st, m.cancelWhy, m.cancelledAt = Cancelled, reason, now.UTC()
	m.ver++
	h.expect(t, "cancel", err, nil, evs, []shared.Event{PurchaseOrderCancelled{Header: h.header(now), PONumber: h.number(), AssignmentID: "asg-1", ReleaseNo: 1, Reason: reason}})
}

func (h *poHarness) expire(t *rapid.T) {
	now := h.ackNow(t)
	evs, err := h.p.Expire(now)
	m := h.m
	switch {
	case m.st != Issued:
		h.cov.ran("refused:expire:state")
		h.expect(t, "expire", err, shared.ErrIllegalTransition, evs, nil)
	case !now.After(m.ackBy):
		h.cov.ran("refused:expire:early")
		h.expect(t, "expire", err, shared.ErrIllegalTransition, evs, nil)
	default:
		h.cov.ran("ok:expire")
		m.st = Expired
		m.ver++
		h.expect(t, "expire", err, nil, evs, []shared.Event{PurchaseOrderExpired{Header: h.header(now), PONumber: h.number(), AssignmentID: "asg-1",
			ReleaseNo: 1, NodeID: "n-1", AckBy: m.ackBy}})
	}
}

func (h *poHarness) deferCancel(t *rapid.T) {
	reason, valid := drawCancelReason(t)
	h.applyDefer(t, reason, valid, h.later(t))
}

func (h *poHarness) applyDefer(t *rapid.T, reason string, valid bool, now time.Time) {
	changed, err := h.p.DeferCancel(reason, now)
	m := h.m
	var want error
	switch {
	case m.st != AckProcessing:
		h.cov.ran("refused:defer:state")
		want = shared.ErrIllegalTransition
	case m.pending != nil:
		h.cov.ran("noop:defer") // a request already pending: no-op, whatever the reason
	case !valid:
		h.cov.ran("refused:defer:reason")
		want = shared.ErrValidation
	default:
		h.cov.ran("ok:defer")
		m.pending = &CancelRequest{Reason: reason, At: now.UTC()}
		m.ver++
		h.expect(t, "defer", err, nil, nil, nil)
		if !changed {
			t.Fatal("a new cancel request reported no change")
		}
		return
	}
	h.expect(t, "defer", err, want, nil, nil)
	if changed {
		t.Fatalf("a refused or repeated cancel request reported a change (%v)", err)
	}
}

func (h *poHarness) refuseCancel(t *rapid.T) { h.applyRefuse(t, h.later(t)) }

func (h *poHarness) applyRefuse(t *rapid.T, now time.Time) {
	evs, err := h.p.RefuseCancel(now)
	m := h.m
	switch {
	case m.st != Accepted && m.st != ShipmentProcessing && m.st != Shipped:
		h.cov.ran("refused:refuse")
		h.expect(t, "refuse", err, shared.ErrIllegalTransition, evs, nil)
	case !m.refusedAt.IsZero():
		h.cov.ran("noop:refuse")
		h.expect(t, "second refusal", err, nil, evs, nil)
	default:
		h.cov.ran("ok:refuse")
		m.refusedAt = now.UTC()
		m.ver++
		h.expect(t, "refuse", err, nil, evs, []shared.Event{PurchaseOrderCancelRefused{Header: h.header(now), PONumber: h.number(),
			AssignmentID: "asg-1", ReleaseNo: 1, State: m.st, ReasonCode: CancelAfterAcknowledgement}})
	}
}

// --- labels ------------------------------------------------------------------------------------

// labelState predicts the state refusal of a label command: nil in ACCEPTED.
func (h *poHarness) labelState() (string, error) {
	switch h.m.st {
	case Accepted:
		return "", nil
	case Issued, AckProcessing:
		return "early", ErrLabelBeforeAcceptance
	}
	return "state", shared.ErrIllegalTransition
}

type labelDraw struct {
	l     Label
	fault bool
}

func drawLabel(t *rapid.T) labelDraw {
	no := rapid.IntRange(1, 4).Draw(t, "pkg")
	d := labelDraw{l: Label{PackageNo: no, LabelRef: fmt.Sprintf("L-%d", no), TrackingNumber: fmt.Sprintf("T-%d", rapid.IntRange(1, 4).Draw(t, "trk")), Carrier: "CAR"}}
	switch rapid.IntRange(0, 11).Draw(t, "labelFault") {
	case 0:
		d.l.PackageNo, d.fault = rapid.SampledFrom([]int{0, MaxPackageNo + 1}).Draw(t, "badPkg"), true
	case 1:
		d.l.Carrier, d.fault = "", true
	case 2:
		d.l.LabelRef, d.fault = " L", true
	case 3:
		d.l.TrackingNumber, d.fault = strings.Repeat("t", MaxText+1), true
	case 4:
		d.l.PackageNo, d.l.LabelRef, d.l.TrackingNumber = MaxPackageNo, "L-max", "T-max"
	}
	return d
}

func (h *poHarness) addLabels(t *rapid.T) {
	n := rapid.IntRange(1, 3).Draw(t, "n")
	in := make([]labelDraw, n)
	for i := range in {
		in[i] = drawLabel(t)
	}
	if held := slices.Sorted(maps.Keys(h.m.labels)); len(held) > 0 && rapid.IntRange(0, 3).Draw(t, "resend") == 0 {
		in = []labelDraw{{l: h.m.labels[rapid.SampledFrom(held).Draw(t, "heldPkg")]}} // an identical label is ignored
	}
	h.applyAddLabels(t, in)
}

// predictLabels applies the labels in order to a copy of the model's labels: a fault or a clash
// refuses the whole command, an identical label is ignored.
func (h *poHarness) predictLabels(in []labelDraw) (map[int]Label, string) {
	next := map[int]Label{}
	for k, v := range h.m.labels {
		next[k] = v
	}
	for _, d := range in {
		if d.fault {
			return nil, "invalid"
		}
		dup := false
		for _, e := range next {
			if e == d.l {
				dup = true
				break
			}
			if e.PackageNo == d.l.PackageNo || e.TrackingNumber == d.l.TrackingNumber {
				return nil, "clash"
			}
		}
		if !dup {
			next[d.l.PackageNo] = d.l
		}
	}
	return next, ""
}

func (h *poHarness) applyAddLabels(t *rapid.T, in []labelDraw) {
	labels := make([]Label, len(in))
	for i, d := range in {
		labels[i] = d.l
	}
	err := h.p.AddLabels(labels)
	if label, want := h.labelState(); want != nil {
		h.cov.ran("refused:addLabels:" + label)
		h.expect(t, "add labels", err, want, nil, nil)
		return
	}
	next, refusal := h.predictLabels(in)
	if refusal != "" {
		h.cov.ran("refused:addLabels:" + refusal)
		h.expect(t, "add labels", err, shared.ErrValidation, nil, nil)
		return
	}
	h.expect(t, "add labels", err, nil, nil, nil)
	if len(next) == len(h.m.labels) {
		h.cov.ran("noop:addLabels")
		return
	}
	h.cov.ran("ok:addLabels")
	h.m.labels = next
	h.m.ver++
}

func drawPackageNos(t *rapid.T) ([]int, bool) {
	nos := rapid.SliceOfNDistinct(rapid.IntRange(1, 6), 1, 4, func(i int) int { return i }).Draw(t, "pkgs")
	switch rapid.IntRange(0, 9).Draw(t, "planFault") {
	case 0:
		return []int{}, false
	case 1:
		return append(nos, nos[0]), false
	case 2:
		return append(nos, rapid.SampledFrom([]int{0, MaxPackageNo + 1}).Draw(t, "badNo")), false
	case 3:
		many := make([]int, MaxPackages+1)
		for i := range many {
			many[i] = i + 1
		}
		return many, false
	}
	return nos, true
}

func (h *poHarness) labelPlan(t *rapid.T) {
	nos, valid := drawPackageNos(t)
	h.applyLabelPlan(t, nos, valid)
}

func (h *poHarness) applyLabelPlan(t *rapid.T, nos []int, valid bool) {
	have, missing, err := h.p.LabelPlan(nos)
	if !valid {
		h.cov.ran("refused:labelPlan:invalid")
		h.expect(t, "label plan", err, shared.ErrValidation, nil, nil)
		return
	}
	var wantHave []Label
	var wantMissing []int
	for _, n := range nos {
		if l, ok := h.m.labels[n]; ok {
			wantHave = append(wantHave, l)
		} else {
			wantMissing = append(wantMissing, n)
		}
	}
	slices.SortFunc(wantHave, func(a, b Label) int { return a.PackageNo - b.PackageNo })
	if label, want := h.labelState(); want != nil && (len(wantMissing) > 0 || (h.m.st != ShipmentProcessing && h.m.st != Shipped)) {
		h.cov.ran("refused:labelPlan:" + label)
		h.expect(t, "label plan", err, want, nil, nil)
		return
	}
	if h.m.st == Accepted {
		h.cov.ran("ok:labelPlan")
	} else {
		h.cov.ran("ok:labelPlan:held")
	}
	h.expect(t, "label plan", err, nil, nil, nil)
	if !reflect.DeepEqual(have, wantHave) || !reflect.DeepEqual(missing, wantMissing) {
		t.Fatalf("LabelPlan(%v) = %v, %v; want %v, %v", nos, have, missing, wantHave, wantMissing)
	}
}

// --- shipment ----------------------------------------------------------------------------------

type shipDraw struct {
	in    ShipInput
	exact bool // the tracking numbers are exactly the labelled ones, in any order
}

func (h *poHarness) heldTracks(t *rapid.T) []string {
	var tracks []string
	for _, no := range slices.Sorted(maps.Keys(h.m.labels)) {
		tracks = append(tracks, h.m.labels[no].TrackingNumber)
	}
	if len(tracks) < 2 {
		return tracks
	}
	return rapid.Permutation(tracks).Draw(t, "trackOrder")
}

func (h *poHarness) drawShip(t *rapid.T) shipDraw {
	d := shipDraw{in: ShipInput{TrackingNumbers: h.heldTracks(t), TransactionID: "tx-9", ShippedAt: at(t, propT0.Add(2*time.Hour))}, exact: true}
	switch rapid.IntRange(0, 6).Draw(t, "tracking") {
	case 0:
		d.in.TrackingNumbers, d.exact = nil, len(h.m.labels) == 0
	case 1:
		d.in.TrackingNumbers, d.exact = append(d.in.TrackingNumbers, "T-EXTRA"), false
	case 2:
		if n := len(d.in.TrackingNumbers); n > 0 {
			d.in.TrackingNumbers, d.exact = append(d.in.TrackingNumbers, d.in.TrackingNumbers[0]), false // a repeated number
		}
	case 3:
		if n := len(d.in.TrackingNumbers); n > 0 {
			d.in.TrackingNumbers[n-1], d.exact = "T-OTHER", false // right count, one unknown
		}
	}
	switch rapid.IntRange(0, 5).Draw(t, "shipFault") {
	case 0:
		d.in.TransactionID = rapid.SampledFrom([]string{"", "bad id"}).Draw(t, "badTx")
	case 1:
		d.in.ShippedAt = time.Time{}
	}
	return d
}

func (h *poHarness) ship(t *rapid.T) { h.applyShip(t, h.drawShip(t)) }

func (h *poHarness) predictShip(d shipDraw) (string, error) {
	switch {
	case h.m.st == Issued || h.m.st == AckProcessing:
		return "refused:ship:early", ErrConfirmWithoutLabel
	case h.m.st != Accepted:
		return "refused:ship:state", shared.ErrIllegalTransition
	case d.in.TransactionID != "tx-9" || d.in.ShippedAt.IsZero():
		return "refused:ship:input", shared.ErrValidation
	case !d.exact || len(h.m.labels) == 0:
		return "refused:ship:labels", ErrConfirmWithoutLabel
	}
	return "ok:ship", nil
}

func (h *poHarness) applyShip(t *rapid.T, d shipDraw) {
	evs, err := h.p.SubmitShipmentConfirmation(d.in)
	label, want := h.predictShip(d)
	h.cov.ran(label)
	if want == nil {
		h.m.st = ShipmentProcessing
		h.m.shipment = &Shipment{TransactionID: d.in.TransactionID, ShippedAt: d.in.ShippedAt.UTC(), TrackingNumbers: slices.Clone(d.in.TrackingNumbers)}
		h.m.ver++
	}
	h.expect(t, "ship", err, want, evs, nil)
	if len(d.in.TrackingNumbers) > 0 {
		d.in.TrackingNumbers[0] = "T-CALLER-CHANGED" // the caller's slice is not aliased
	}
}

func (h *poHarness) shipOutcome(t *rapid.T) {
	h.applyShipOutcome(t, rapid.Bool().Draw(t, "success"), at(t, propT0.Add(3*time.Hour)))
}

func (h *poHarness) applyShipOutcome(t *rapid.T, success bool, now time.Time) {
	evs, err := h.p.ApplyShipmentOutcome(success, now)
	m := h.m
	if m.st != ShipmentProcessing {
		h.cov.ran("refused:shipOutcome")
		h.expect(t, "shipment outcome", err, shared.ErrIllegalTransition, evs, nil)
		return
	}
	m.ver++
	if !success {
		h.cov.ran("ok:shipOutcome:failed")
		m.st, m.shipment = Accepted, nil
		h.expect(t, "shipment outcome", err, nil, evs, nil)
		return
	}
	h.cov.ran("ok:shipOutcome:shipped")
	m.st = Shipped
	h.expect(t, "shipment outcome", err, nil, evs, []shared.Event{VendorShipmentConfirmed{Header: h.header(now), PONumber: h.number(), AssignmentID: "asg-1",
		NodeID: "n-1", TrackingNumbers: slices.Clone(m.shipment.TrackingNumbers), ShippedAt: m.shipment.ShippedAt, RequiredShipBy: m.shipBy}})
}

// --- advance -----------------------------------------------------------------------------------

// advance runs the next legal command of the happy path through the same checked helpers, so the
// deep states are reached; in a terminal state it does nothing.
func (h *poHarness) advance(t *rapid.T) {
	m := h.m
	switch m.st {
	case Issued:
		d := ackDraw{in: AckInput{Decision: Accept, Lines: h.fullAck(), TransactionID: "tx-1"}, covers: true, decOK: true}
		if rapid.IntRange(0, 3).Draw(t, "advReject") == 0 {
			d.in.Decision, d.in.ReasonCode = Reject, OutOfStock
		}
		h.applyAck(t, d, at(t, m.ackBy.Add(-time.Minute)))
	case AckProcessing:
		if m.pending == nil && rapid.Bool().Draw(t, "advDefer") {
			h.applyDefer(t, "withdrawn", true, h.later(t))
			return
		}
		h.applyAckOutcome(t, rapid.IntRange(0, 3).Draw(t, "advAckFails") != 0, h.later(t))
	case Accepted:
		h.advanceAccepted(t)
	case ShipmentProcessing:
		h.applyShipOutcome(t, rapid.IntRange(0, 3).Draw(t, "advShipFails") != 0, at(t, propT0.Add(3*time.Hour)))
	case Shipped:
		if rapid.Bool().Draw(t, "advRefuseShipped") {
			h.applyRefuse(t, h.later(t))
			return
		}
		h.applyLabelPlan(t, slices.Sorted(maps.Keys(m.labels)), true) // re-request the held labels
	}
}

func (h *poHarness) advanceAccepted(t *rapid.T) {
	m := h.m
	switch {
	case len(m.labels) == 0 || rapid.IntRange(0, 4).Draw(t, "advMoreLabels") == 0:
		no := 1
		for m.labels[no] != (Label{}) {
			no++
		}
		h.applyAddLabels(t, []labelDraw{{l: Label{PackageNo: no, LabelRef: fmt.Sprintf("L-%d", no), TrackingNumber: fmt.Sprintf("T-ADV-%d", no), Carrier: "CAR"}}})
	case m.refusedAt.IsZero() && rapid.IntRange(0, 3).Draw(t, "advRefuse") == 0:
		h.applyRefuse(t, h.later(t))
	default:
		h.applyShip(t, shipDraw{in: ShipInput{TrackingNumbers: h.heldTracks(t), TransactionID: "tx-9", ShippedAt: at(t, propT0.Add(2*time.Hour))}, exact: true})
	}
}
