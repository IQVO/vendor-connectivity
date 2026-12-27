package bdd_test

// Step vocabulary of the partner-application scenarios: the approval is handed
// to the real consumer as partner-onboarding's CloudEvent.

import (
	"encoding/json"
	"strings"

	"github.com/cucumber/godog"

	inboundkafka "github.com/claudioed/vendor-connectivity/internal/adapters/inbound/kafka"
)

func (w *world) approve(partnerID, name, lanes string, window int) error {
	data := map[string]any{"applicationId": "app-1", "partnerId": partnerID, "legalName": name,
		"lanes": strings.Split(lanes, ","), "approvedAt": "2026-10-22T13:00:00Z"}
	if window > 0 {
		data["ackWindowMinutes"] = window
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	c := &inboundkafka.Consumer{Name: "partner", Topic: "partners", Handlers: inboundkafka.PartnerOnboardingHandlers(w.svc), Logger: w.cfg.Logger}
	return w.feed(c, inboundkafka.TypePartnerApplicationApproved, "app-1", string(raw))
}

func registerPartner(sc *godog.ScenarioContext, w *world) {
	sc.Step(`^partner-onboarding approves "([^"]*)" as "([^"]*)" for lanes "([^"]*)" with an acknowledgement window of (\d+) minutes$`, w.approve)
	sc.Step(`^partner-onboarding approves "([^"]*)" as "([^"]*)" for lanes "([^"]*)" with no acknowledgement window$`, func(id, name, lanes string) error {
		return w.approve(id, name, lanes, 0)
	})
}
