package usecases

import (
	"context"
	"errors"
	"strings"

	"github.com/claudioed/vendor-connectivity/internal/application/ports"
	"github.com/claudioed/vendor-connectivity/internal/application/requests"
	"github.com/claudioed/vendor-connectivity/internal/domain/purchaseorder"
	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

// AnswerCancelRequest is policy AnswerCancelRequest (ADR 0017): on
// FulfillmentCancelRequested it answers for the purchase order of exactly that
// release (assignmentId + releaseNo). An ISSUED order is cancelled
// (PurchaseOrderCancelled); an accepted one refuses once
// (PurchaseOrderCancelRefused, no state change). An ACK_PROCESSING order holds
// the request until the acknowledgement settles (ruling A-VC-R1: a refusal is
// final); ProcessSubmission answers it in the same unit of work. An EXPIRED, REJECTED or
// CANCELLED order already answered with its own event, and an unknown release
// has nothing to answer: both are logged no-ops.
func (s *Service) AnswerCancelRequest(ctx context.Context, eventID, eventType string, in requests.CancelRequested) error {
	return s.consume(ctx, eventID, eventType, func(ctx context.Context) error {
		p, err := s.d.Orders.FindByRelease(ctx, in.AssignmentID, in.ReleaseNo)
		if errors.Is(err, ports.ErrNotFound) {
			s.cfg.Logger.InfoContext(ctx, "cancel request for an unknown release; nothing to answer",
				"assignmentId", sanitizeLog(in.AssignmentID), "releaseNo", in.ReleaseNo)
			return nil
		}
		if err != nil {
			return err
		}
		var evs []shared.Event
		changed := false
		switch p.State() {
		case purchaseorder.Issued:
			evs, err = p.Cancel(requestedReason(in.Reason), s.d.Clock.Now())
		case purchaseorder.AckProcessing:
			changed, err = p.DeferCancel(requestedReason(in.Reason), s.d.Clock.Now())
		default:
			evs, err = p.RefuseCancel(s.d.Clock.Now())
		}
		if errors.Is(err, shared.ErrIllegalTransition) {
			s.cfg.Logger.InfoContext(ctx, "cancel request needs no answer", "poNumber", sanitizeLog(string(p.Number())), "state", sanitizeLog(string(p.State())))
			return nil
		}
		if err != nil || (len(evs) == 0 && !changed) {
			return err
		}
		return s.saveOrder(ctx, p, evs)
	})
}

// requestedReason is "cancel requested: <reason>" (bare prefix when the
// producer sent no reason), sanitised and capped like every cancel reason.
func requestedReason(reason string) string {
	if strings.TrimSpace(reason) == "" {
		return "cancel requested"
	}
	return cancelReason("cancel requested: " + reason)
}
