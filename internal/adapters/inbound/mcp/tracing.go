package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

const tracerName = "github.com/claudioed/vendor-connectivity/internal/adapters/inbound/mcp"

// spanToolNames bounds the span names: a tool name in a request is
// client-chosen. TestEveryToolHasItsOwnSpanName pins it to tools/list.
var spanToolNames = map[string]bool{
	"poll_purchase_orders": true, "get_purchase_order": true,
	"poll_inbound_shipments": true, "get_inbound_shipment": true,
	"list_vendor_nodes": true, "get_vendor_node": true, "get_node_scorecard": true,
	"get_transaction": true, "get_vendor": true,
}

// traceToolCalls gives every tools/call one span, including the calls the SDK
// refuses before a handler runs. The error text is never recorded: it can
// quote the arguments.
func traceToolCalls(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != "tools/call" {
			return next(ctx, method, req)
		}
		name := "unknown"
		if p, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && p != nil && spanToolNames[p.Name] {
			name = p.Name
		}
		ctx, span := otel.Tracer(tracerName).Start(ctx, "mcp.tool "+name)
		defer span.End()
		span.SetAttributes(attribute.String("mcp.tool.name", name))

		res, err := next(ctx, method, req)
		if r, ok := res.(*mcp.CallToolResult); err != nil || (ok && r != nil && r.IsError) {
			span.SetStatus(codes.Error, "tool call failed")
		}
		return res, err
	}
}
