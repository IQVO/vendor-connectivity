package usecases_test

import (
	"testing"

	"github.com/claudioed/vendor-connectivity/internal/application/usecases"
	"github.com/claudioed/vendor-connectivity/internal/domain/purchaseorder"
)

// pendingCancel acknowledges po (decision, reason) without processing it, then
// delivers the same cancel request twice and a second request: while
// ACK_PROCESSING nothing is answered (ruling A-VC-R1).
func (h *harness) pendingCancel(po, decision, reason string) {
	h.t.Helper()
	_, err := h.svc.SubmitAcknowledgement(h.ctx, ackAll("V-1", po, decision, reason))
	h.must(err)
	h.must(h.svc.AnswerCancelRequest(h.ctx, "evt-q1", cancelRequestedType, cancelRequested("asg-1", 1)))
	h.must(h.svc.AnswerCancelRequest(h.ctx, "evt-q1", cancelRequestedType, cancelRequested("asg-1", 1))) // redelivery
	h.must(h.svc.AnswerCancelRequest(h.ctx, "evt-q2", cancelRequestedType, cancelRequested("asg-1", 1))) // a second request
	o, err := h.store.Orders().Get(h.ctx, purchaseorder.Number(po))
	h.must(err)
	if o.State() != purchaseorder.AckProcessing || !o.CancelRequestPending() || !o.CancelRefusedAt().IsZero() {
		h.t.Fatalf("the request is held while ACK_PROCESSING: state=%s pending=%v", o.State(), o.CancelRequestPending())
	}
	if h.countOf("PurchaseOrderCancelRefused") != 0 || h.countOf("PurchaseOrderCancelled") != 0 {
		h.t.Fatalf("nothing is answered while ACK_PROCESSING: %v", h.eventNames())
	}
}

func (h *harness) answers() (refused, cancelled int) {
	return h.countOf("PurchaseOrderCancelRefused"), h.countOf("PurchaseOrderCancelled")
}

func TestPendingCancelIsRefusedOnceTheAckIsAccepted(t *testing.T) {
	h, po := poFixture(t, usecases.Config{})
	h.pendingCancel(po, "ACCEPT", "")
	h.processAll()
	if o := h.order(po); o.State != "ACCEPTED" {
		t.Fatalf("state = %s", o.State)
	}
	h.must(h.svc.AnswerCancelRequest(h.ctx, "evt-q1", cancelRequestedType, cancelRequested("asg-1", 1))) // late redelivery
	if r, c := h.answers(); r != 1 || c != 0 {
		t.Fatalf("refused once: %v", h.eventNames())
	}
}

func TestPendingCancelCancelsWhenTheAckFails(t *testing.T) {
	h, po := poFixture(t, usecases.Config{Knobs: usecases.Knobs{TxFailureRate: 0.5}})
	h.rand.Values = []float64{0.1} // the acknowledgement write fails on purpose
	h.pendingCancel(po, "ACCEPT", "")
	h.processAll()
	if o := h.order(po); o.State != "CANCELLED" {
		t.Fatalf("state = %s", o.State)
	}
	if got := h.cancelReason(po); got != "cancel requested: CUSTOMER_REQUEST" {
		t.Fatalf("reason = %q", got)
	}
	if r, c := h.answers(); r != 0 || c != 1 {
		t.Fatalf("cancelled once: %v", h.eventNames())
	}
}

func TestPendingCancelNeedsNoAnswerWhenTheAckRejects(t *testing.T) {
	h, po := poFixture(t, usecases.Config{})
	h.pendingCancel(po, "REJECT", "OUT_OF_STOCK")
	h.processAll()
	o, err := h.store.Orders().Get(h.ctx, purchaseorder.Number(po))
	h.must(err)
	if o.State() != purchaseorder.Rejected || o.CancelRequestPending() {
		t.Fatalf("state=%s pending=%v", o.State(), o.CancelRequestPending())
	}
	if r, c := h.answers(); r != 0 || c != 0 || h.countOf("PurchaseOrderRejected") != 1 {
		t.Fatalf("only PurchaseOrderRejected: %v", h.eventNames())
	}
}
