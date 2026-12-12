package purchaseorder

import (
	"fmt"
	"time"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

// RefuseCancel answers a cancel request that reached an order the vendor
// already acknowledged (ACK_PROCESSING, ACCEPTED, SHIPMENT_PROCESSING or
// SHIPPED): the state does not change, cancelRefusedAt is recorded and
// PurchaseOrderCancelRefused is raised with reasonCode
// CANCEL_AFTER_ACKNOWLEDGEMENT. A second refusal returns no event. An ISSUED
// order is cancelled instead, and an EXPIRED, REJECTED or CANCELLED one has
// nothing to refuse: both are illegal transitions.
func (p *PurchaseOrder) RefuseCancel(now time.Time) ([]shared.Event, error) {
	switch p.state {
	case AckProcessing, Accepted, ShipmentProcessing, Shipped:
	default:
		return nil, fmt.Errorf("%w: a cancel request is refused only after acknowledgement (state %s)", shared.ErrIllegalTransition, p.state)
	}
	if !p.cancelRefusedAt.IsZero() {
		return nil, nil
	}
	p.cancelRefusedAt = now.UTC()
	p.version++
	return []shared.Event{PurchaseOrderCancelRefused{Header: shared.Header{Version: p.version, At: p.cancelRefusedAt}, PONumber: p.number,
		AssignmentID: p.assignmentID, ReleaseNo: p.releaseNo, State: p.state, ReasonCode: CancelAfterAcknowledgement}}, nil
}
