package purchaseorder

import (
	"errors"
	"testing"
	"time"
)

// An ACCEPTED order with no label cannot be confirmed with an empty tracking list: the empty list
// "matched" the zero labels and left a SHIPMENT_PROCESSING order that Restore rejects (found by
// TestPurchaseOrderLifecycleProp).
func TestShipmentConfirmationWithoutAnyLabelIsRefused(t *testing.T) {
	at0 := time.Date(2026, 10, 22, 13, 0, 0, 0, time.UTC)
	p, _, err := Issue(NewOrder{AssignmentID: "asg-1", ReleaseNo: 1, VendorID: "V-1", NodeID: "n-1", OrderID: "ord-1", GroupNo: 1, Tier: NextDay,
		RequiredShipBy: at0.Add(8 * time.Hour), Lines: []NewLine{{ListingID: "lst-1", Quantity: 2}}, AckWindow: 4 * time.Hour}, at0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.SubmitAcknowledgement(AckInput{Decision: Accept, Lines: []AckLine{{LineNo: 1, Quantity: 2}}, TransactionID: "tx-1"}, at0); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ApplyAckOutcome(true, at0); err != nil {
		t.Fatal(err)
	}
	for _, tracks := range [][]string{nil, {}} {
		_, err := p.SubmitShipmentConfirmation(ShipInput{TrackingNumbers: tracks, ShippedAt: at0.Add(time.Hour), TransactionID: "tx-2"})
		if !errors.Is(err, ErrConfirmWithoutLabel) || p.State() != Accepted {
			t.Fatalf("tracks %#v: err = %v, state %s; want ErrConfirmWithoutLabel and ACCEPTED", tracks, err, p.State())
		}
	}
}
