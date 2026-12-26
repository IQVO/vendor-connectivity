package kafka

import (
	"context"
	"errors"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/claudioed/vendor-connectivity/internal/application/errdesc"
)

// consumerTracerName is the instrumentation scope of the consumer spans.
const consumerTracerName = "vendor-connectivity/inbound/kafka"

// headerCarrier adapts a kafka-go header slice to propagation.TextMapCarrier
// for READING the W3C traceparent/tracestate the producer's outbox relay
// published, so the consumer span becomes a child of the span that enqueued the
// event. kafka-go has no OTel instrumentation of its own. It is read-only: Set
// is a no-op because a consumer never re-injects into the message it read.
type headerCarrier struct {
	headers []kafkago.Header
}

var _ propagation.TextMapCarrier = headerCarrier{}

// Get returns the value of the first header with the given key, or "".
func (c headerCarrier) Get(key string) string {
	for _, h := range c.headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}

// Set is a no-op: see the type comment.
func (c headerCarrier) Set(string, string) {}

// Keys lists every header key present.
func (c headerCarrier) Keys() []string {
	keys := make([]string, 0, len(c.headers))
	for _, h := range c.headers {
		keys = append(keys, h.Key)
	}
	return keys
}

// handleTraced runs one handling attempt of msg inside a consumer span named
// "<topic> process", parented to the trace carried in the message headers (a
// message without them starts a new trace). The ctx the handlers receive
// carries that span, so the use case's logs get its trace_id and any event the
// handler enqueues continues the same trace. A returned error marks the span.
func (c *Consumer) handleTraced(ctx context.Context, msg kafkago.Message) error {
	topic := msg.Topic
	if topic == "" {
		topic = c.Topic
	}
	ctx = otel.GetTextMapPropagator().Extract(ctx, headerCarrier{headers: msg.Headers})
	ctx, span := otel.Tracer(consumerTracerName).Start(ctx, topic+" process",
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			semconv.MessagingSystemKafka,
			semconv.MessagingDestinationName(topic),
			semconv.MessagingOperationName("process"),
		),
	)
	defer span.End()

	err := c.HandleMessage(ctx, msg.Value)
	if err != nil {
		desc := errdesc.Safe(err)
		span.RecordError(errors.New(desc))
		span.SetStatus(codes.Error, desc)
		return &tracedError{error: err, span: span.SpanContext()}
	}
	return nil
}

// tracedError keeps the consumer span of a failed attempt, so the run loop's
// log lines and the dead-letter publish join its trace after the span ended.
type tracedError struct {
	error
	span trace.SpanContext
}

func (e *tracedError) Unwrap() error { return e.error }

// withSpanOf returns ctx carrying the consumer span context err came from.
func withSpanOf(ctx context.Context, err error) context.Context {
	var te *tracedError
	if errors.As(err, &te) && te.span.IsValid() {
		return trace.ContextWithSpanContext(ctx, te.span)
	}
	return ctx
}
