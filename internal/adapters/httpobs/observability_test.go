package httpobs_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/claudioed/vendor-connectivity/internal/adapters/httpobs"
)

func TestChainSkipsProbesAndNamesSpansByRoute(t *testing.T) {
	old := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(old) })
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))

	r := chi.NewRouter()
	httpobs.UseObservability(r, "svc", nil)
	ok := func(http.ResponseWriter, *http.Request) {}
	for _, p := range []string{"/healthz", "/readyz", "/things/{id}"} {
		r.Get(p, ok)
	}
	for _, p := range []string{"/healthz", "/readyz", "/things/42"} {
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, p, nil))
	}
	spans := rec.Ended()
	if len(spans) != 1 || spans[0].Name() != "/things/{id}" {
		t.Fatalf("spans = %v", spans)
	}
}
