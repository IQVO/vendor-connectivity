package usecases_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/application/ports"
	"github.com/claudioed/vendor-connectivity/internal/application/requests"
	"github.com/claudioed/vendor-connectivity/internal/application/views"
	"github.com/claudioed/vendor-connectivity/internal/domain/network"
	"github.com/claudioed/vendor-connectivity/internal/domain/purchaseorder"
	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
	"github.com/claudioed/vendor-connectivity/internal/domain/submission"
	"github.com/claudioed/vendor-connectivity/internal/domain/vendor"
)

// smOutcomes is every outcome the coverage twin requires.
var smOutcomes = []string{
	"ok:release", "dup:release:replay", "dup:redeliver",
	"cancelRequest:cancel", "cancelRequest:defer", "cancelRequest:pending", "cancelRequest:refuse", "cancelRequest:refused", "cancelRequest:none", "cancelRequest:unknown",
	"sourcingCancel:cancel", "sourcingCancel:none",
	"ok:ack", "refused:ack:suspended", "refused:ack:unknown", "refused:ack:foreign", "refused:ack:partial", "refused:ack:window", "refused:ack:already",
	"process:ack:accepted", "process:ack:rejected", "process:ack:failed", "process:ship:shipped", "process:ship:failed",
	"pending:refused", "pending:cancelled", "pending:dropped",
	"ok:label:issued", "ok:label:held", "refused:label:early", "refused:label:state", "refused:label:suspended",
	"ok:ship", "refused:ship:early", "refused:ship:state", "refused:ship:labels", "refused:ship:suspended",
	"ok:expire", "ok:suspend", "noop:suspend", "ok:reinstate", "noop:reinstate",
}

func smRelease(a string) requests.ReleasedToNode {
	return requests.ReleasedToNode{AssignmentID: a, ReleaseNo: 1, OrderID: "ord-" + a, GroupNo: 1, NodeID: "n-1", RequiredShipBy: t0.Add(smShipByAfter),
		Tier: "NEXT_DAY", Lines: []requests.ReleasedLine{{ListingID: "lst-1", Quantity: 2}, {ListingID: "lst-2", Quantity: 1}}}
}

// consume runs one consumer call and keeps it for a redelivery with the same CloudEvents id.
func (h *smHarness) consume(t *rapid.T, what string, call func(id string) error) {
	id := h.eventID()
	if err := call(id); err != nil {
		t.Fatalf("%s (%s): %v", what, id, err)
	}
	h.last = func() error { return call(id) }
}

// expectErr checks a use case's error against the model's prediction.
func expectErr(t *rapid.T, what string, err, want error) {
	t.Helper()
	switch {
	case want != nil && !errors.Is(err, want):
		t.Fatalf("%s: err = %v, want %v", what, err, want)
	case want == nil && err != nil:
		t.Fatalf("%s: unexpected error %v", what, err)
	}
}

// --- consumers ---------------------------------------------------------------------------------

func (h *smHarness) release(t *rapid.T) { h.doRelease(t, smPick(t)) }

func (h *smHarness) doRelease(t *rapid.T, a string) {
	h.consume(t, "release", func(id string) error {
		return h.svc.IssueOnRelease(h.ctx, id, "FulfillmentReleasedToNode", smRelease(a))
	})
	if h.order(a) != nil {
		h.cov.ran("dup:release:replay") // the same assignment+releaseNo finds its order (A1)
		return
	}
	h.cov.ran("ok:release")
	now := h.clock.Now()
	ackBy := now.Add(smAckWindow)
	if shipBy := t0.Add(smShipByAfter); shipBy.Before(ackBy) {
		ackBy = shipBy
	}
	o := &smOrder{po: smPO(a), st: purchaseorder.Issued, ackBy: ackBy}
	h.m.orders[a] = o
	h.publish(o.po, smIssued)
}

// redeliver re-sends the last consumed event with the same CloudEvents id: nothing changes.
func (h *smHarness) redeliver(t *rapid.T) {
	if h.last == nil {
		return
	}
	h.cov.ran("dup:redeliver")
	if err := h.last(); err != nil {
		t.Fatalf("redelivery: %v", err)
	}
}

func (h *smHarness) cancelRequest(t *rapid.T) { h.doCancelRequest(t, smPick(t)) }

func (h *smHarness) doCancelRequest(t *rapid.T, a string) {
	h.consume(t, "cancel request", func(id string) error {
		return h.svc.AnswerCancelRequest(h.ctx, id, "FulfillmentCancelRequested", requests.CancelRequested{AssignmentID: a, ReleaseNo: 1, Reason: "customer"})
	})
	o := h.order(a)
	switch {
	case o == nil:
		h.cov.ran("cancelRequest:unknown")
	case o.st == purchaseorder.Issued:
		h.cov.ran("cancelRequest:cancel")
		h.cancelled(o)
	case o.st == purchaseorder.AckProcessing && o.pending:
		h.cov.ran("cancelRequest:pending")
	case o.st == purchaseorder.AckProcessing:
		h.cov.ran("cancelRequest:defer")
		o.pending = true
	case o.st == purchaseorder.Accepted || o.st == purchaseorder.ShipmentProcessing || o.st == purchaseorder.Shipped:
		h.refuse(o, "cancelRequest:refuse", "cancelRequest:refused")
	default:
		h.cov.ran("cancelRequest:none")
	}
}

// cancelled moves the order to CANCELLED: PurchaseOrderCancelled goes to the events and the
// analytics topic, two CloudEvents with the same type and subject (ADR 0004, ADR 0017).
func (h *smHarness) cancelled(o *smOrder) {
	o.st = purchaseorder.Cancelled
	h.publish(o.po, smCancelled)
	h.publish(o.po, smCancelled)
}

// refuse publishes the one PurchaseOrderCancelRefused of an accepted order.
func (h *smHarness) refuse(o *smOrder, first, again string) {
	if o.refused {
		h.cov.ran(again)
		return
	}
	h.cov.ran(first)
	o.refused = true
	h.publish(o.po, smCancelRefuse)
}

func (h *smHarness) sourcingCancel(t *rapid.T) {
	a := smPick(t)
	h.consume(t, "sourcing cancel", func(id string) error {
		return h.svc.CancelOnSourcingCancel(h.ctx, id, "FulfillmentCancelled", requests.FulfillmentCancelled{AssignmentID: a, Reason: "x"})
	})
	if o := h.order(a); o != nil && o.st == purchaseorder.Issued {
		h.cov.ran("sourcingCancel:cancel")
		h.cancelled(o)
		return
	}
	h.cov.ran("sourcingCancel:none") // an order past ISSUED stays as it is (A15), an unknown one is a no-op (A16)
}

// --- vendor writes -----------------------------------------------------------------------------

// writeGate predicts the refusal every vendor write meets before the domain: a suspended vendor
// (G30), then an unknown order, then another vendor's order.
func (h *smHarness) writeGate(vendorID string, o *smOrder) (string, error) {
	switch {
	case vendorID == "V-1" && !h.m.active:
		return "suspended", vendor.ErrVendorSuspended
	case o == nil:
		return "unknown", ports.ErrNotFound
	case vendorID != "V-1":
		return "foreign", network.ErrNodeNotOwnedByVendor
	}
	return "", nil
}

func (h *smHarness) predictAck(o *smOrder, vendorID string, partial bool) (string, error) {
	if label, err := h.writeGate(vendorID, o); err != nil {
		return label, err
	}
	now := h.clock.Now()
	switch {
	case o.st == purchaseorder.Cancelled:
		return "cancelled", shared.ErrIllegalTransition
	case o.st == purchaseorder.Expired || (o.st == purchaseorder.Issued && now.After(o.ackBy)):
		return "window", purchaseorder.ErrAckWindowClosed
	case o.st != purchaseorder.Issued:
		return "already", purchaseorder.ErrAlreadyAcknowledged
	case partial:
		return "partial", purchaseorder.ErrPartialAcknowledgement
	}
	return "", nil
}

func (h *smHarness) ack(t *rapid.T) {
	a := smPick(t)
	switch rapid.IntRange(0, 7).Draw(t, "ackKind") {
	case 0:
		h.doAck(t, a, "V-2", "ACCEPT", false)
	case 1:
		h.doAck(t, a, "V-1", "ACCEPT", true)
	case 2, 3:
		h.doAck(t, a, "V-1", "REJECT", false)
	default:
		h.doAck(t, a, "V-1", "ACCEPT", false)
	}
}

func (h *smHarness) doAck(t *rapid.T, a, vendorID, decision string, partial bool) {
	o := h.order(a)
	in := requests.Acknowledgement{VendorID: vendorID, PONumber: smPO(a), Decision: decision,
		Lines: []requests.AckLine{{LineNo: 1, Quantity: 2}, {LineNo: 2, Quantity: 1}}}
	if decision == "REJECT" {
		in.ReasonCode = "OUT_OF_STOCK"
	}
	if partial {
		in.Lines = in.Lines[:1]
	}
	got, err := h.svc.SubmitAcknowledgement(h.ctx, in)
	label, want := h.predictAck(o, vendorID, partial)
	expectErr(t, "ack "+a, err, want)
	if want != nil {
		h.cov.ran("refused:ack:" + label)
		h.noSubmission(t, vendorID, got.TransactionID)
		return
	}
	h.cov.ran("ok:ack")
	h.freshTx(t, got.TransactionID)
	o.st, o.decision = purchaseorder.AckProcessing, decision
	h.m.subs = append(h.m.subs, smSub{tx: got.TransactionID, po: o.po, kind: submission.KindAcknowledgement})
}

// freshTx asserts the minted transaction id was never returned before (ids are minted, not modelled).
func (h *smHarness) freshTx(t *rapid.T, tx string) {
	if tx == "" || h.m.txSeen[tx] {
		t.Fatalf("transaction id %q is empty or not fresh", tx)
	}
	h.m.txSeen[tx] = true
}

// noSubmission asserts a refused write left no submission behind (the unit rolled back).
func (h *smHarness) noSubmission(t *rapid.T, vendorID, tx string) {
	if tx == "" {
		return
	}
	if _, err := h.svc.GetTransaction(h.ctx, vendorID, tx); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("a refused write left transaction %s: %v", tx, err)
	}
}

func (h *smHarness) predictLabel(o *smOrder, missing []int) (string, error) {
	if label, err := h.writeGate("V-1", o); err != nil {
		return label, err
	}
	switch {
	case len(missing) == 0 && (o.st == purchaseorder.ShipmentProcessing || o.st == purchaseorder.Shipped):
		return "held", nil
	case o.st == purchaseorder.Accepted && len(missing) == 0:
		return "held", nil
	case o.st == purchaseorder.Accepted:
		return "issued", nil
	case o.st == purchaseorder.Issued || o.st == purchaseorder.AckProcessing:
		return "early", purchaseorder.ErrLabelBeforeAcceptance
	}
	return "state", shared.ErrIllegalTransition
}

func (h *smHarness) label(t *rapid.T) {
	h.doLabel(t, smPick(t), rapid.SliceOfNDistinct(rapid.IntRange(1, 3), 1, 3, func(i int) int { return i }).Draw(t, "pkgs"))
}

func (h *smHarness) doLabel(t *rapid.T, a string, pkgs []int) {
	o := h.order(a)
	var missing []int
	for _, n := range pkgs {
		if o == nil || !slices.Contains(o.labels, n) {
			missing = append(missing, n)
		}
	}
	calls := len(h.ship.Calls)
	in := requests.LabelRequest{VendorID: "V-1", PONumber: smPO(a)}
	for _, n := range pkgs {
		in.Packages = append(in.Packages, requests.LabelPackage{PackageNo: n})
	}
	got, err := h.svc.RequestLabel(h.ctx, in)
	label, want := h.predictLabel(o, missing)
	expectErr(t, "label "+a, err, want)
	if want != nil {
		h.cov.ran("refused:label:" + label)
		return
	}
	h.cov.ran("ok:label:" + label)
	h.checkLabelCalls(t, o, missing, calls)
	o.labels = slices.Sorted(slices.Values(append(o.labels, missing...)))
	h.m.labelCalls += len(missing)
	want2 := views.LabelResponse{PONumber: o.po}
	for _, n := range slices.Sorted(slices.Values(pkgs)) {
		want2.Labels = append(want2.Labels, views.Label{PackageNo: n, LabelRef: fmt.Sprintf("lbl-%s-%d", o.po, n), TrackingNumber: smTrack(o.po, n), Carrier: "carrier-a"})
	}
	if !reflect.DeepEqual(got, want2) {
		t.Fatalf("RequestLabel(%v) = %+v, want %+v", pkgs, got, want2)
	}
}

// checkLabelCalls: shipping-and-tracking is called once per missing package, in request order, with
// the deterministic Idempotency-Key vc-label-<poNumber>-<packageNo> (A19).
func (h *smHarness) checkLabelCalls(t *rapid.T, o *smOrder, missing []int, before int) {
	var keys []string
	for _, n := range missing {
		keys = append(keys, fmt.Sprintf("vc-label-%s-%d", o.po, n))
	}
	if got := h.ship.Keys[before:]; !slices.Equal(got, keys) {
		t.Fatalf("IssueLabel keys %v, want %v", got, keys)
	}
}

func (h *smHarness) predictShip(o *smOrder, exact bool) (string, error) {
	if label, err := h.writeGate("V-1", o); err != nil {
		return label, err
	}
	switch {
	case o.st == purchaseorder.Issued || o.st == purchaseorder.AckProcessing:
		return "early", purchaseorder.ErrConfirmWithoutLabel
	case o.st != purchaseorder.Accepted:
		return "state", shared.ErrIllegalTransition
	case !exact || len(o.labels) == 0:
		return "labels", purchaseorder.ErrConfirmWithoutLabel
	}
	return "", nil
}

func (h *smHarness) shipConfirm(t *rapid.T) {
	h.doShip(t, smPick(t), rapid.IntRange(0, 3).Draw(t, "exact") != 0)
}

func (h *smHarness) doShip(t *rapid.T, a string, exact bool) {
	o := h.order(a)
	var tracks []string
	if o != nil {
		for _, n := range o.labels {
			tracks = append(tracks, smTrack(o.po, n))
		}
	}
	if !exact || len(tracks) == 0 {
		tracks, exact = append(tracks, "TRK-BOGUS"), false
	}
	got, err := h.svc.SubmitShipmentConfirmation(h.ctx, requests.ShipmentConfirmation{VendorID: "V-1", PONumber: smPO(a), ShippedAt: h.clock.Now(), TrackingNumbers: tracks})
	label, want := h.predictShip(o, exact)
	expectErr(t, "ship "+a, err, want)
	if want != nil {
		h.cov.ran("refused:ship:" + label)
		h.noSubmission(t, "V-1", got.TransactionID)
		return
	}
	h.cov.ran("ok:ship")
	h.freshTx(t, got.TransactionID)
	o.st = purchaseorder.ShipmentProcessing
	h.m.subs = append(h.m.subs, smSub{tx: got.TransactionID, po: o.po, kind: submission.KindShipmentConfirmation})
}

// --- processing, expiry, vendor state ----------------------------------------------------------

func (h *smHarness) process(t *rapid.T) { h.doProcess(t, rapid.IntRange(0, 3).Draw(t, "fail") == 0) }

// doProcess runs one pass over every due submission; the failure knob fires for all or none of them.
func (h *smHarness) doProcess(t *rapid.T, fail bool) {
	h.clock.Advance(time.Duration(rapid.IntRange(1, 30).Draw(t, "min")) * time.Minute)
	v := 0.99
	if fail {
		v = 0
	}
	h.rand.Values = slices.Repeat([]float64{v}, len(h.m.subs))
	n, err := h.svc.ProcessDueSubmissions(h.ctx)
	if err != nil || n != len(h.m.subs) {
		t.Fatalf("ProcessDueSubmissions = %d, %v; want %d outcomes", n, err, len(h.m.subs))
	}
	for _, s := range h.m.subs {
		h.processed(t, s, !fail)
	}
	h.m.subs = nil
}

func (h *smHarness) processed(t *rapid.T, s smSub, ok bool) {
	var o *smOrder
	for _, c := range h.m.orders {
		if c.po == s.po {
			o = c
		}
	}
	if s.kind == submission.KindAcknowledgement {
		h.ackSettled(o, ok)
	} else {
		h.shipSettled(o, ok)
	}
	h.publish(s.tx, smProcessed)
	want := string(submission.Failure)
	if ok {
		want = string(submission.Success)
	}
	if v, err := h.svc.GetTransaction(h.ctx, "V-1", s.tx); err != nil || v.Status != want {
		t.Fatalf("transaction %s = %+v, %v; want %s", s.tx, v, err, want)
	}
}

func (h *smHarness) ackSettled(o *smOrder, ok bool) {
	switch {
	case !ok:
		h.cov.ran("process:ack:failed")
		o.st = purchaseorder.Issued
	case o.decision == "ACCEPT":
		h.cov.ran("process:ack:accepted")
		o.st = purchaseorder.Accepted
		h.publish(o.po, smAccepted)
	default:
		h.cov.ran("process:ack:rejected")
		o.st = purchaseorder.Rejected
		h.publish(o.po, smRejected)
	}
	if !o.pending {
		return
	}
	o.pending = false // the deferred cancel request is answered in the same unit (ADR 0017)
	switch o.st {
	case purchaseorder.Accepted:
		h.refuse(o, "pending:refused", "pending:refused")
	case purchaseorder.Issued:
		h.cov.ran("pending:cancelled")
		h.cancelled(o)
	default:
		h.cov.ran("pending:dropped")
	}
}

func (h *smHarness) shipSettled(o *smOrder, ok bool) {
	if !ok {
		h.cov.ran("process:ship:failed")
		o.st = purchaseorder.Accepted
		return
	}
	h.cov.ran("process:ship:shipped")
	o.st = purchaseorder.Shipped
	h.publish(o.po, smShipped)
}

// expire moves the clock past the window and runs the expiry sweep.
func (h *smHarness) expire(t *rapid.T) {
	h.clock.Advance(smAckWindow + time.Hour)
	n, err := h.svc.ExpireUnacknowledged(h.ctx)
	want := 0
	for _, o := range h.m.orders {
		if o.st == purchaseorder.Issued && h.clock.Now().After(o.ackBy) {
			o.st = purchaseorder.Expired
			h.publish(o.po, smExpired)
			want++
		}
	}
	if err != nil || n != want {
		t.Fatalf("ExpireUnacknowledged = %d, %v; want %d", n, err, want)
	}
	if want > 0 {
		h.cov.ran("ok:expire")
	}
}

func (h *smHarness) suspend(t *rapid.T) {
	v, err := h.svc.SuspendVendor(h.ctx, "V-1", "")
	if err != nil || v.State != string(vendor.Suspended) {
		t.Fatalf("suspend: %+v, %v", v, err)
	}
	if !h.m.active {
		h.cov.ran("noop:suspend")
		return
	}
	h.cov.ran("ok:suspend")
	h.m.active = false
	h.publish("V-1", smSuspended)
}

func (h *smHarness) reinstate(t *rapid.T) {
	v, err := h.svc.ReinstateVendor(h.ctx, "V-1")
	if err != nil || v.State != string(vendor.Active) {
		t.Fatalf("reinstate: %+v, %v", v, err)
	}
	if h.m.active {
		h.cov.ran("noop:reinstate")
		return
	}
	h.cov.ran("ok:reinstate")
	h.m.active = true
	h.publish("V-1", smReinstated)
}

// advance runs the next legal use case of one order's happy path; a suspended vendor is reinstated first.
func (h *smHarness) advance(t *rapid.T) {
	if !h.m.active {
		h.reinstate(t)
		return
	}
	a := smPick(t)
	o := h.order(a)
	switch {
	case o == nil:
		h.doRelease(t, a)
	case o.st == purchaseorder.Issued && !h.clock.Now().After(o.ackBy):
		h.doAck(t, a, "V-1", rapid.SampledFrom([]string{"ACCEPT", "ACCEPT", "ACCEPT", "REJECT"}).Draw(t, "advDecision"), false)
	case o.st == purchaseorder.AckProcessing && rapid.IntRange(0, 2).Draw(t, "advDefer") == 0: // defer, or repeat a deferred request
		h.doCancelRequest(t, a)
	case o.st == purchaseorder.AckProcessing || o.st == purchaseorder.ShipmentProcessing:
		h.doProcess(t, rapid.IntRange(0, 4).Draw(t, "advFail") == 0)
	case o.st == purchaseorder.Accepted && len(o.labels) == 0:
		h.doLabel(t, a, []int{1, 2})
	case o.st == purchaseorder.Accepted:
		h.doShip(t, a, true)
	default:
		h.doCancelRequest(t, a)
	}
}
