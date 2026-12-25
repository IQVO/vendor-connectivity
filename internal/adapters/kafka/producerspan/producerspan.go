// Package producerspan is the producer span of every message this service
// publishes (the outbox relay and the dead-letter writers).
package producerspan

import (
	"context"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "vendor-connectivity/kafka/producer"

// Extract returns ctx carrying the trace context of headers, if any.
func Extract(ctx context.Context, headers []kafkago.Header) context.Context {
	carrier := propagation.MapCarrier{}
	for _, h := range headers {
		carrier[h.Key] = string(h.Value)
	}
	return otel.GetTextMapPropagator().Extract(ctx, carrier)
}

// Start opens a "<topic> publish" span under the span of ctx and returns a copy
// of headers carrying that span's trace context, plus the func that ends the
// span with the outcome of the write.
func Start(ctx context.Context, topic string, headers []kafkago.Header) ([]kafkago.Header, func(error)) {
	ctx, span := otel.Tracer(tracerName).Start(ctx, topic+" publish",
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			semconv.MessagingSystemKafka,
			semconv.MessagingDestinationName(topic),
			semconv.MessagingOperationName("publish"),
		),
	)
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	out := make([]kafkago.Header, 0, len(headers)+len(carrier))
	for _, h := range headers {
		if _, replaced := carrier[h.Key]; !replaced {
			out = append(out, h)
		}
	}
	for _, k := range otel.GetTextMapPropagator().Fields() {
		if v, ok := carrier[k]; ok {
			out = append(out, kafkago.Header{Key: k, Value: []byte(v)})
		}
	}
	return out, func(err error) {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}
}
