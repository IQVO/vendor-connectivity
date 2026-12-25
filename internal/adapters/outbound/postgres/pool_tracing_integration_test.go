//go:build integration

package postgres_test

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/claudioed/vendor-connectivity/internal/adapters/outbound/postgres"
	"github.com/claudioed/vendor-connectivity/internal/testing/pgtest"
)

func TestPoolTracesQueriesWithoutParameterValues(t *testing.T) {
	old := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(old) })
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	otel.SetTracerProvider(tp)

	pool, err := postgres.NewPool(context.Background(), pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	ctx, parent := tp.Tracer("test").Start(context.Background(), "parent")
	var got string
	if err := pool.QueryRow(ctx, "SELECT $1::text", "secret-value").Scan(&got); err != nil {
		t.Fatal(err)
	}
	parent.End()

	traced := false
	for _, s := range rec.Ended() {
		for _, a := range s.Attributes() {
			traced = traced || strings.Contains(a.Value.String(), "SELECT $1::text")
			if strings.Contains(a.Value.String(), "secret-value") {
				t.Errorf("span %s carries the parameter: %s", s.Name(), a.Key)
			}
		}
	}
	if !traced {
		t.Fatal("no span carries the statement")
	}
}
