package kafka

import (
	"context"
	"fmt"
	"strings"
	"testing"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"

	ce "github.com/cloudevents/sdk-go/v2/event"
)

// quotingError stands for a Postgres error, whose text quotes argument values.
type quotingError struct{}

func (quotingError) Error() string    { return `invalid input syntax for type integer: "s3cret"` }
func (quotingError) SQLState() string { return "22P02" }

type sinkWriter struct{ msgs []kafkago.Message }

func (w *sinkWriter) WriteMessages(_ context.Context, msgs ...kafkago.Message) error {
	w.msgs = append(w.msgs, msgs...)
	return nil
}
func (w *sinkWriter) Close() error { return nil }

func recordSpans(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })
	return rec
}

func spanText(spans []sdktrace.ReadOnlySpan) string {
	var b strings.Builder
	for _, s := range spans {
		fmt.Fprint(&b, s.Status().Description)
		for _, e := range s.Events() {
			for _, a := range e.Attributes {
				fmt.Fprint(&b, " ", a.Value.String())
			}
		}
	}
	return b.String()
}

// checkSinks fails when the value reached a sink, or the SQLSTATE did not.
func checkSinks(t *testing.T, cause error, spans []sdktrace.ReadOnlySpan) {
	t.Helper()
	w := &sinkWriter{}
	if err := publishDeadLetter(context.Background(), w, "t.dlq", kafkago.Message{Topic: "t"}, cause); err != nil {
		t.Fatal(err)
	}
	sinks := map[string]string{"log": sanitizeErr(cause), "span": spanText(spans)}
	for _, h := range w.msgs[0].Headers {
		if h.Key == "x-dlq-error" {
			sinks["x-dlq-error"] = string(h.Value)
		}
	}
	for name, got := range sinks {
		if strings.Contains(got, "s3cret") || !strings.Contains(got, "22P02") {
			t.Errorf("%s = %q, want SQLSTATE 22P02 and no value", name, got)
		}
	}
}

func TestConsumerSinksNeverQuoteValues(t *testing.T) {
	rec := recordSpans(t)
	c := &Consumer{Name: "probe", Topic: "t", Handlers: map[string]HandlerFunc{
		"probe": func(context.Context, ce.Event) error { return fmt.Errorf("save: %w", quotingError{}) },
	}}
	err := c.handleTraced(context.Background(), kafkago.Message{Topic: "t", Value: []byte(`{"specversion":"1.0","id":"e1","source":"s","type":"probe"}`)})
	checkSinks(t, err, rec.Ended())
}
