package usecases_test

import (
	"testing"

	"github.com/claudioed/vendor-connectivity/internal/application/requests"
	"github.com/claudioed/vendor-connectivity/internal/application/usecases"
	"github.com/claudioed/vendor-connectivity/internal/domain/purchaseorder"
)

const cancelRequestedType = "FulfillmentCancelRequested"

func cancelRequested(assignment string, releaseNo int) requests.CancelRequested {
	return requests.CancelRequested{AssignmentID: assignment, ReleaseNo: releaseNo, Reason: "CUSTOMER_REQUEST"}
}

func (h *harness) countOf(name string) int {
	n := 0
	for _, e := range h.eventNames() {
		if e == name {
			n++
		}
	}
	return n
}

func TestAnswerCancelRequestCancelsAnIssuedOrder(t *testing.T) {
	h := newHarness(t, usecases.Config{})
	h.onboard("V-1")
	h.vendorNode("n-1", "V-1", 60)
	po := h.issue("asg-1", "n-1")
	h.must(h.svc.AnswerCancelRequest(h.ctx, "evt-q1", cancelRequestedType, cancelRequested("asg-1", 1)))
	if o := h.order(po); o.State != "CANCELLED" {
		t.Fatalf("state = %s", o.State)
	}
	if got := h.cancelReason(po); got != "cancel requested: CUSTOMER_REQUEST" {
		t.Fatalf("reason = %q", got)
	}
	if h.countOf("PurchaseOrderCancelled") != 1 || h.countOf("PurchaseOrderCancelRefused") != 0 {
		t.Fatalf("events = %v", h.eventNames())
	}
}

func TestAnswerCancelRequestRefusesAnAcceptedOrderOnce(t *testing.T) {
	h := newHarness(t, usecases.Config{})
	h.onboard("V-1")
	h.vendorNode("n-1", "V-1", 60)
	po := h.issue("asg-1", "n-1")
	h.accept("V-1", po)
	h.must(h.svc.AnswerCancelRequest(h.ctx, "evt-q1", cancelRequestedType, cancelRequested("asg-1", 1)))
	h.must(h.svc.AnswerCancelRequest(h.ctx, "evt-q1", cancelRequestedType, cancelRequested("asg-1", 1))) // redelivery
	h.must(h.svc.AnswerCancelRequest(h.ctx, "evt-q2", cancelRequestedType, cancelRequested("asg-1", 1))) // a second request
	if o := h.order(po); o.State != "ACCEPTED" {
		t.Fatalf("a refused order keeps its state: %+v", o)
	}
	if h.countOf("PurchaseOrderCancelRefused") != 1 || h.countOf("PurchaseOrderCancelled") != 0 {
		t.Fatalf("events = %v", h.eventNames())
	}
	o, err := h.store.Orders().Get(h.ctx, purchaseorder.Number(po))
	h.must(err)
	if o.CancelRefusedAt().IsZero() {
		t.Fatal("the refusal is recorded on the order")
	}
}

func TestAnswerCancelRequestLeavesAnOrderWithAnAnswer(t *testing.T) {
	h := newHarness(t, usecases.Config{})
	h.onboard("V-1")
	h.vendorNode("n-1", "V-1", 60)
	po := h.issue("asg-1", "n-1")
	h.must(h.svc.CancelOnSourcingCancel(h.ctx, "evt-c1", "FulfillmentCancelled", requests.FulfillmentCancelled{AssignmentID: "asg-1", Reason: "customer cancelled"}))
	before := h.store.Counts()
	h.must(h.svc.AnswerCancelRequest(h.ctx, "evt-q1", cancelRequestedType, cancelRequested("asg-1", 1)))
	after := h.store.Counts()
	if after.OutboxEvents != before.OutboxEvents || after.VersionSum != before.VersionSum || h.cancelReason(po) != "customer cancelled" {
		t.Fatalf("a cancelled order changes nothing: %+v vs %+v", after, before)
	}
}

func TestAnswerCancelRequestUnknownReleaseIsANoOp(t *testing.T) {
	h := newHarness(t, usecases.Config{})
	h.onboard("V-1")
	h.vendorNode("n-1", "V-1", 60)
	po := h.issue("asg-1", "n-1")
	before := h.store.Counts()
	h.must(h.svc.AnswerCancelRequest(h.ctx, "evt-q1", cancelRequestedType, cancelRequested("asg-unknown", 1)))
	h.must(h.svc.AnswerCancelRequest(h.ctx, "evt-q2", cancelRequestedType, cancelRequested("asg-1", 7)))
	after := h.store.Counts()
	if after.OutboxEvents != before.OutboxEvents || after.VersionSum != before.VersionSum || h.order(po).State != "ISSUED" {
		t.Fatalf("an unknown release changes nothing: %+v vs %+v", after, before)
	}
}
