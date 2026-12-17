package kafka_test

import (
	"context"
	"errors"
	"testing"

	kafkaconsumer "github.com/claudioed/vendor-connectivity/internal/adapters/inbound/kafka"
	"github.com/claudioed/vendor-connectivity/internal/domain/purchaseorder"
)

// cancelRequestedEvent is the order-sourcing example of FulfillmentCancelRequested
// plus a field this context does not know, which must be ignored.
func cancelRequestedEvent(id, carrier string, releaseNo int) []byte {
	return event(id, kafkaconsumer.TypeCancelRequested, carrier, m{
		"assignmentId": carrier, "releaseNo": releaseNo, "orderId": "ord-9001", "groupNo": 1, "reason": "CUSTOMER_REQUEST",
		"somethingNew": []int{1},
	})
}

func TestCancelRequestCancelsTheIssuedOrderWithTheRequestedReason(t *testing.T) {
	f := vendorFixture(t)
	ctx := context.Background()
	c := f.sourcing()
	if err := c.HandleMessage(ctx, mergedRelease("r1", "asg-1", 1)); err != nil {
		t.Fatal(err)
	}
	if err := c.HandleMessage(ctx, cancelRequestedEvent("c1", "asg-1", 1)); err != nil {
		t.Fatal(err)
	}
	po, err := f.store.Orders().Get(ctx, purchaseorder.NumberFor("asg-1", 1))
	if err != nil {
		t.Fatal(err)
	}
	if po.State() != purchaseorder.Cancelled || po.CancelReason() != "cancel requested: CUSTOMER_REQUEST" {
		t.Fatalf("order = %s %q, want CANCELLED with the requested reason", po.State(), po.CancelReason())
	}
}

func TestCancelRequestThatCannotDecodeIsDeadLetteredAndChangesNothing(t *testing.T) {
	f := vendorFixture(t)
	ctx := context.Background()
	if err := f.sourcing().HandleMessage(ctx, mergedRelease("r1", "asg-1", 1)); err != nil {
		t.Fatal(err)
	}
	before := f.store.Counts()
	bad := event("c1", kafkaconsumer.TypeCancelRequested, "asg-1", m{"assignmentId": "asg-1", "releaseNo": "one", "reason": "CUSTOMER_REQUEST"})
	reader := newFakeReader(bad)
	if err := runUntilCommits(t, f.sourcing(), reader, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v", err)
	}
	if got := len(f.dlq.published()); got != 1 {
		t.Fatalf("dead-lettered messages = %d, want 1", got)
	}
	if got := f.store.Counts(); got.Orders != before.Orders || got.OutboxEvents != before.OutboxEvents {
		t.Fatalf("a poison request changes nothing: %+v vs %+v", got, before)
	}
	if po, err := f.store.Orders().Get(ctx, purchaseorder.NumberFor("asg-1", 1)); err != nil || po.State() != purchaseorder.Issued {
		t.Fatalf("the order stays ISSUED: %v %v", po, err)
	}
}
