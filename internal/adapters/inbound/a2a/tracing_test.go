package a2a

import (
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestSkillSpansAreBoundedAndQuoteNoClientText(t *testing.T) {
	old := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(old) })
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))

	w := newWire(t, newFixture(t).deps())
	w.skill(t, "client-secret-skill", map[string]any{})
	w.skill(t, skillGetPurchaseOrder, map[string]any{"client-secret-field": 1})

	spans := rec.Ended()
	if len(spans) != 2 || spans[0].Name() != "a2a.skill unknown" || spans[1].Name() != "a2a.skill "+skillGetPurchaseOrder {
		t.Fatalf("spans = %v", spans)
	}
	for _, s := range spans {
		if s.Status().Code != codes.Error || strings.Contains(s.Status().Description, "secret") {
			t.Errorf("%s status = %+v", s.Name(), s.Status())
		}
	}
}
