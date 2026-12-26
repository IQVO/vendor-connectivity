package httpclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestClientSpanCarriesTraceContextAndNoQuery(t *testing.T) {
	tp, prop := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	t.Cleanup(func() { otel.SetTracerProvider(tp); otel.SetTextMapPropagator(prop) })
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	otel.SetTextMapPropagator(propagation.TraceContext{})

	var query, traceparent string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		query, traceparent = r.URL.RawQuery, r.Header.Get("traceparent")
	}))
	defer srv.Close()

	b := newBase(srv.URL, nil, nil)
	if err := b.do(context.Background(), http.MethodGet, "/x?email=jane@example.invalid", "", nil, nil); err != nil {
		t.Fatal(err)
	}
	if query != "email=jane@example.invalid" || traceparent == "" {
		t.Fatalf("on the wire: query %q, traceparent %q", query, traceparent)
	}
	spans := rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("spans = %d", len(spans))
	}
	for _, a := range spans[0].Attributes() {
		if strings.Contains(a.Value.String(), "jane") {
			t.Errorf("span attribute %s quotes the query: %s", a.Key, a.Value.String())
		}
	}

	srv.Close()
	err := b.do(context.Background(), http.MethodGet, "/x?email=jane@example.invalid", "", nil, nil)
	if err == nil || strings.Contains(err.Error(), "jane") {
		t.Fatalf("error = %v", err)
	}
}
