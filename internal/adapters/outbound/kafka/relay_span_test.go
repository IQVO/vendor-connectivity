package kafka_test

import (
	"context"
	"testing"

	segmentio "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	outboundkafka "github.com/claudioed/vendor-connectivity/internal/adapters/outbound/kafka"
	"github.com/claudioed/vendor-connectivity/internal/application/outbox"
)

type captureWriter struct{ msgs []segmentio.Message }

func (w *captureWriter) WriteMessages(_ context.Context, m ...segmentio.Message) error {
	w.msgs = append(w.msgs, m...)
	return nil
}

func TestRelaySinkProducerSpanContinuesTheStoredTrace(t *testing.T) {
	tp, prop := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	t.Cleanup(func() { otel.SetTracerProvider(tp); otel.SetTextMapPropagator(prop) })
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	otel.SetTextMapPropagator(propagation.TraceContext{})

	w := &captureWriter{}
	err := outboundkafka.NewRelaySinkWithWriter(w).Send(context.Background(), outbox.Message{Topic: "t", Headers: []outbox.Header{
		{Key: "traceparent", Value: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	spans := rec.Ended()
	if len(spans) != 1 || spans[0].Name() != "t publish" || spans[0].Parent().SpanID().String() != "00f067aa0ba902b7" {
		t.Fatalf("spans = %v", spans)
	}
	h := w.msgs[0].Headers
	want := "00-4bf92f3577b34da6a3ce929d0e0e4736-" + spans[0].SpanContext().SpanID().String() + "-01"
	if len(h) != 1 || string(h[0].Value) != want {
		t.Fatalf("headers = %v, want traceparent %s", h, want)
	}
}
