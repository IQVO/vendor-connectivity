package kafka_test

import (
	"encoding/json"
	"os"
	"testing"

	"gopkg.in/yaml.v3"

	kafkaconsumer "github.com/claudioed/vendor-connectivity/internal/adapters/inbound/kafka"
)

// The example this repo's apis/asyncapi.yaml restates for
// PartnerApplicationApproved goes through the real handler: the channel address,
// the type and the data names in the contract are the ones the code reads.
func TestPartnerApplicationApprovedExampleOfTheContractOnboardsTheVendor(t *testing.T) {
	raw, err := os.ReadFile("../../../../apis/asyncapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Channels map[string]struct {
			Address string `yaml:"address"`
		} `yaml:"channels"`
		Components struct {
			Messages map[string]struct {
				Examples []struct {
					Payload map[string]any `yaml:"payload"`
				} `yaml:"examples"`
			} `yaml:"messages"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	if got := spec.Channels["partnerOnboardingEvents"].Address; got != kafkaconsumer.PartnerOnboarding {
		t.Fatalf("channel address = %q", got)
	}
	examples := spec.Components.Messages["PartnerApplicationApproved"].Examples
	if len(examples) != 1 {
		t.Fatalf("examples = %d", len(examples))
	}
	payload := examples[0].Payload
	if payload["type"] != kafkaconsumer.TypePartnerApplicationApproved {
		t.Fatalf("type = %v", payload["type"])
	}
	msg, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)
	if err := partners(f).HandleMessage(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	data, ok := payload["data"].(map[string]any)
	if !ok {
		t.Fatalf("data = %T", payload["data"])
	}
	got, err := f.svc.GetVendor(t.Context(), data["partnerId"].(string))
	if err != nil || got.Name != data["legalName"] || got.AckWindowMinutes != data["ackWindowMinutes"] {
		t.Fatalf("account = %+v %v, want the example's values", got, err)
	}
}
