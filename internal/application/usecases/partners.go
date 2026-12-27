package usecases

import (
	"context"

	"github.com/claudioed/vendor-connectivity/internal/application/requests"
)

// OnPartnerApproved is the policy on partner-onboarding's
// PartnerApplicationApproved with the VENDOR lane (ADR 0020): it onboards the
// vendor account named by the application and publishes VendorOnboarded, with
// the inbox claim, the account and the outbox row in one unit of work. An
// account that already exists is left unchanged: a warning is logged and the
// message counts as processed. Invalid data returns the validation error, so
// nothing is committed, the claim included.
func (s *Service) OnPartnerApproved(ctx context.Context, eventID, eventType string, in requests.OnboardVendor) error {
	if err := in.Validate(); err != nil {
		return err
	}
	return s.consume(ctx, eventID, eventType, func(ctx context.Context) error {
		_, created, err := s.onboardIfAbsent(ctx, in)
		if err == nil && !created {
			s.cfg.Logger.WarnContext(ctx, "partner application approved but the vendor account already exists; left unchanged",
				"eventId", sanitizeLog(eventID), "type", sanitizeLog(eventType), "vendorId", sanitizeLog(in.VendorID))
		}
		return err
	})
}
