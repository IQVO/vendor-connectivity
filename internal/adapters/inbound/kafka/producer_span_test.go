package kafka_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	kafkaconsumer "github.com/claudioed/vendor-connectivity/internal/adapters/inbound/kafka"
)

// A payload that does not decode is dead-lettered inside the consumer's trace,
// and neither the spans nor the dead-letter headers quote it.
func TestDeadLetterJoinsTheConsumeSpanWithoutQuotingThePayload(t *testing.T) {
	tp, prop := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	t.Cleanup(func() { otel.SetTracerProvider(tp); otel.SetTextMapPropagator(prop) })
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	otel.SetTextMapPropagator(propagation.TraceContext{})

	dlq := &fakeDLQWriter{}
	reader := newFakeReader(event("e1", kafkaconsumer.TypeNodeActivated, "s-1", map[string]any{"nodeId": map[string]any{"v": "secret-value"}}))
	consumer := &kafkaconsumer.Consumer{
		Name: "probe", Topic: "t", Logger: testLogger(), Retry: fastRetry, Reader: reader, DLQ: dlq,
		Handlers: kafkaconsumer.NodeHandlers(nil),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() { _ = consumer.Run(ctx) }()
	for len(rec.Ended()) < 2 && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	spans := rec.Ended()
	if len(spans) != 2 {
		t.Fatalf("spans = %d", len(spans))
	}
	consume, publish := spans[0], spans[1]
	if publish.SpanKind() != trace.SpanKindProducer || publish.Parent().SpanID() != consume.SpanContext().SpanID() {
		t.Fatalf("dead-letter span %q is not a producer child of %q", publish.Name(), consume.Name())
	}
	if strings.Contains(consume.Status().Description, "secret") {
		t.Errorf("status = %q", consume.Status().Description)
	}
	for _, m := range dlq.published() {
		for _, h := range m.Headers {
			if h.Key == "x-dlq-error" && strings.Contains(string(h.Value), "secret") {
				t.Errorf("x-dlq-error = %s", h.Value)
			}
		}
	}
}
