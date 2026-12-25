package mcp_test

import (
	"context"
	"slices"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func recordSpans(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	old := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(old) })
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	return rec
}

func TestEveryToolHasItsOwnSpanName(t *testing.T) {
	rec := recordSpans(t)
	h := newHarness(t)
	session := h.session
	tools, err := session.ListTools(context.Background(), nil)
	must(t, err)
	var want []string
	for _, tool := range tools.Tools {
		want = append(want, "mcp.tool "+tool.Name)
		// No arguments: the SDK or the use case refuses, and the span says so.
		_, _ = session.CallTool(context.Background(), &sdk.CallToolParams{Name: tool.Name})
	}
	_, _ = session.CallTool(context.Background(), &sdk.CallToolParams{Name: "client-chosen-name"})
	want = append(want, "mcp.tool unknown")

	var got []string
	for _, s := range rec.Ended() {
		got = append(got, s.Name())
		if s.Status().Code != codes.Error || s.Status().Description != "tool call failed" {
			t.Errorf("%s status = %+v", s.Name(), s.Status())
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("spans = %v, want %v", got, want)
	}
}
