//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/claudioed/vendor-connectivity/internal/adapters/outbound/postgres"
	"github.com/claudioed/vendor-connectivity/internal/testing/pgtest"
)

// Postgres error texts quote argument values: the query span keeps the
// SQLSTATE and never the text.
func TestPoolSpansCarryNoRawPostgresError(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })

	pool, err := postgres.NewPool(context.Background(), pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	ctx, parent := provider.Tracer("test").Start(context.Background(), "parent")
	var n int
	err = pool.QueryRow(ctx, `SELECT CAST($1::text AS int)`, "secret-value").Scan(&n)
	parent.End()
	if err == nil || !strings.Contains(err.Error(), "secret-value") {
		t.Fatalf("error = %v, want the caller to still get the Postgres text", err)
	}

	var seen strings.Builder
	for _, s := range recorder.Ended() {
		if !strings.Contains(s.InstrumentationScope().Name, "otelpgx") {
			continue
		}
		fmt.Fprint(&seen, s.Status().Description)
		for _, a := range s.Attributes() {
			fmt.Fprint(&seen, " ", a.Value.String())
		}
		for _, e := range s.Events() {
			for _, a := range e.Attributes {
				fmt.Fprint(&seen, " ", a.Value.String())
			}
		}
	}
	if got := seen.String(); strings.Contains(got, "secret-value") || !strings.Contains(got, "22P02") {
		t.Fatalf("span text = %q, want SQLSTATE 22P02 and no value", got)
	}
}
