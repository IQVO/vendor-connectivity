package purchaseorder

import (
	"fmt"
	"time"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

// RefuseCancel answers a cancel request that reached an order the vendor
// already accepted (ACCEPTED, SHIPMENT_PROCESSING or SHIPPED): the state does
// not change, cancelRefusedAt is recorded and PurchaseOrderCancelRefused is
// raised with reasonCode CANCEL_AFTER_ACKNOWLEDGEMENT. A second refusal returns
// no event. A refusal is final, so an ACK_PROCESSING order defers the request
// (DeferCancel) instead; an ISSUED order is cancelled, and an EXPIRED, REJECTED
// or CANCELLED one has nothing to refuse: all are illegal transitions.
func (p *PurchaseOrder) RefuseCancel(now time.Time) ([]shared.Event, error) {
	switch p.state {
	case Accepted, ShipmentProcessing, Shipped:
	default:
		return nil, fmt.Errorf("%w: a cancel request is refused only after acceptance (state %s)", shared.ErrIllegalTransition, p.state)
	}
	if !p.cancelRefusedAt.IsZero() {
		return nil, nil
	}
	p.cancelRefusedAt = now.UTC()
	p.version++
	return []shared.Event{PurchaseOrderCancelRefused{Header: shared.Header{Version: p.version, At: p.cancelRefusedAt}, PONumber: p.number,
		AssignmentID: p.assignmentID, ReleaseNo: p.releaseNo, State: p.state, ReasonCode: CancelAfterAcknowledgement}}, nil
}

// DeferCancel holds a cancel request that reached an ACK_PROCESSING order: the
// vendor's answer is not known yet, so nothing is answered. ApplyAckOutcome
// answers it in the same command that settles the acknowledgement (ADR 0017).
// It reports whether the order changed; a request already pending is a no-op.
// Any other state is an illegal transition.
func (p *PurchaseOrder) DeferCancel(reason string, now time.Time) (bool, error) {
	if p.state != AckProcessing {
		return false, fmt.Errorf("%w: a cancel request is deferred only while the acknowledgement is processing (state %s)", shared.ErrIllegalTransition, p.state)
	}
	if p.cancelRequest != nil {
		return false, nil
	}
	if !shared.ValidTextN(reason, MaxReason) {
		return false, shared.Invalid("reason must be non-blank, trimmed and at most %d characters", MaxReason)
	}
	p.cancelRequest = &CancelRequest{Reason: reason, At: now.UTC()}
	p.version++
	return true, nil
}

// answerPendingCancel answers the held cancel request once the acknowledgement
// settled: ACCEPTED refuses it, ISSUED (the ack failed) cancels the order, and
// REJECTED needs no answer (order-sourcing completes the cancel on
// PurchaseOrderRejected). The marker is cleared in every case.
func (p *PurchaseOrder) answerPendingCancel(now time.Time) ([]shared.Event, error) {
	r := p.cancelRequest
	if r == nil {
		return nil, nil
	}
	p.cancelRequest = nil
	switch p.state {
	case Accepted:
		return p.RefuseCancel(now)
	case Issued:
		return p.Cancel(r.Reason, now)
	default:
		return nil, nil
	}
}
