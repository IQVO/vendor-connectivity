package kafka

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	ce "github.com/cloudevents/sdk-go/v2/event"

	"github.com/claudioed/vendor-connectivity/internal/application/requests"
	"github.com/claudioed/vendor-connectivity/internal/application/usecases"
	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
	"github.com/claudioed/vendor-connectivity/internal/domain/vendor"
)

// PartnerOnboarding is the topic of partner-onboarding's integration events.
// The contract is restated here and in apis/asyncapi.yaml, never imported.
const PartnerOnboarding = "retailnetwork.partner-onboarding.events"

// TypePartnerApplicationApproved is the only partner-onboarding type this
// context acts on (ADR 0020).
const TypePartnerApplicationApproved = "com.retailnetwork.partner.partner-onboarding.partnerapplication.PartnerApplicationApproved"

// laneVendor is the lane of an application that asks for a vendor account.
const laneVendor = "VENDOR"

// partnerApprovedData is the tolerant local copy of the fields this context
// uses; ackWindowMinutes is only present with the VENDOR lane.
type partnerApprovedData struct {
	PartnerID        string   `json:"partnerId"`
	LegalName        string   `json:"legalName"`
	Lanes            []string `json:"lanes"`
	AckWindowMinutes int      `json:"ackWindowMinutes"`
}

// PartnerOnboardingHandlers maps an approved application with the VENDOR lane
// to the vendor account (partnerId is the vendorId, legalName the name). Data
// the domain refuses can never be applied: it is dead-lettered at once.
func PartnerOnboardingHandlers(svc *usecases.Service) map[string]HandlerFunc {
	return map[string]HandlerFunc{
		TypePartnerApplicationApproved: func(ctx context.Context, e ce.Event) error {
			d, err := decodeData[partnerApprovedData](e)
			if err != nil {
				return err
			}
			if len(d.Lanes) == 0 {
				return fmt.Errorf("%w: lanes is required", errBadPayload)
			}
			if !slices.Contains(d.Lanes, laneVendor) {
				return nil
			}
			err = svc.OnPartnerApproved(ctx, e.ID(), e.Type(),
				requests.OnboardVendor{VendorID: d.PartnerID, Name: d.LegalName, AckWindowMinutes: d.AckWindowMinutes})
			if errors.Is(err, shared.ErrValidation) || errors.Is(err, vendor.ErrAckWindowOutOfRange) {
				return fmt.Errorf("%w: %w", errBadPayload, err)
			}
			return err
		},
	}
}

// NewPartnerOnboardingConsumer reads partner-onboarding's topic under groupID
// (APPLICATION_CONSUMER_GROUP).
func NewPartnerOnboardingConsumer(brokers []string, groupID string, svc *usecases.Service, logger *slog.Logger) *Consumer {
	return newConsumer("partner-onboarding consumer", brokers, PartnerOnboarding, groupID, PartnerOnboardingHandlers(svc), logger)
}
