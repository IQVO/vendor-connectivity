package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	inboundmcp "github.com/claudioed/vendor-connectivity/internal/adapters/inbound/mcp"
	"github.com/claudioed/vendor-connectivity/internal/application/ports"
	"github.com/claudioed/vendor-connectivity/internal/application/requests"
	"github.com/claudioed/vendor-connectivity/internal/application/views"
	"github.com/claudioed/vendor-connectivity/internal/domain/network"
	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

// fzSecret stands for infrastructure detail (a DSN) that must never reach the model.
const fzSecret = "postgres://user:s3cret@db:5432/vendor"

// fzReads records every call and answers with the error picked by sel (0 = success).
type fzReads struct {
	mu    sync.Mutex
	sel   uint8
	calls []string
	poll  []requests.PollQuery
	inb   []requests.InboundPollQuery
}

func (r *fzReads) reset(sel uint8) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sel, r.calls, r.poll, r.inb = sel, nil, nil, nil
}

func (r *fzReads) record(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, name)
	switch r.sel % 8 {
	case 1:
		return ports.ErrNotFound
	case 2:
		return ports.ErrUpstreamUnavailable
	case 3:
		return ports.ErrUpstreamRefused
	case 4:
		return network.ErrNodeNotOwnedByVendor
	case 5:
		return shared.Invalid("bad id")
	case 6:
		return ports.ErrInvalidCursor
	case 7:
		return errors.New("dial " + fzSecret)
	}
	return nil
}

func (r *fzReads) PollPurchaseOrders(_ context.Context, q requests.PollQuery) (views.PurchaseOrderPage, error) {
	err := r.record("poll_purchase_orders")
	r.mu.Lock()
	r.poll = append(r.poll, q)
	r.mu.Unlock()
	return views.PurchaseOrderPage{}, err
}

func (r *fzReads) GetPurchaseOrder(context.Context, string, string) (views.PurchaseOrder, error) {
	return views.PurchaseOrder{}, r.record("get_purchase_order")
}

func (r *fzReads) PollInboundShipments(_ context.Context, q requests.InboundPollQuery) (views.InboundShipmentPage, error) {
	err := r.record("poll_inbound_shipments")
	r.mu.Lock()
	r.inb = append(r.inb, q)
	r.mu.Unlock()
	return views.InboundShipmentPage{}, err
}

func (r *fzReads) GetInboundShipment(context.Context, string, string) (views.InboundShipment, error) {
	return views.InboundShipment{}, r.record("get_inbound_shipment")
}

func (r *fzReads) ListVendorNodes(context.Context, string) (views.VendorNodeList, error) {
	return views.VendorNodeList{}, r.record("list_vendor_nodes")
}

func (r *fzReads) GetNode(context.Context, string, string) (views.VendorNode, error) {
	return views.VendorNode{}, r.record("get_vendor_node")
}

func (r *fzReads) GetScorecard(context.Context, string, string) (views.Scorecard, error) {
	return views.Scorecard{}, r.record("get_node_scorecard")
}

func (r *fzReads) GetTransaction(context.Context, string, string) (views.Transaction, error) {
	return views.Transaction{}, r.record("get_transaction")
}

func (r *fzReads) GetVendor(context.Context, string) (views.VendorAccount, error) {
	return views.VendorAccount{}, r.record("get_vendor")
}

// fzSession connects one in-memory client to the real server over fzReads, once per fuzz process.
func fzSession(tb testing.TB) (*sdk.ClientSession, *fzReads, []string) {
	tb.Helper()
	ctx := context.Background()
	reads := &fzReads{}
	clientTransport, serverTransport := sdk.NewInMemoryTransports()
	serverSession, err := inboundmcp.NewServer(inboundmcp.Deps{Reads: reads}).Connect(ctx, serverTransport, nil)
	if err != nil {
		tb.Fatalf("server connect: %v", err)
	}
	tb.Cleanup(func() { _ = serverSession.Close() })
	session, err := sdk.NewClient(&sdk.Implementation{Name: "fuzz-client", Version: "0"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		tb.Fatalf("client connect: %v", err)
	}
	tb.Cleanup(func() { _ = session.Close() })
	var names []string
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			tb.Fatalf("list tools: %v", err)
		}
		names = append(names, tool.Name)
	}
	return session, reads, names
}

// fzSlugs are the stable error prefixes of a failed tool (the REST problem slugs, plus internal-error).
var fzSlugs = []string{"invalid-cursor:", "validation-failed:", "node-not-owned-by-vendor:", "not-found:", "upstream-unavailable:", "upstream-refused:", "internal-error:"}

func fzText(res *sdk.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// fzCheckResult is the oracle shared by the targets: a failed tool names its slug (or is the SDK's own
// input-schema refusal, before any read) and never leaks infrastructure detail; a successful one reached
// exactly one read.
func fzCheckResult(t *testing.T, res *sdk.CallToolResult, err error, reads *fzReads) {
	t.Helper()
	if err != nil { // a protocol-level refusal of the arguments (schema): nothing was read
		if len(reads.calls) != 0 {
			t.Fatalf("arguments refused (%v) after a read: %v", err, reads.calls)
		}
		return
	}
	text := fzText(res)
	if strings.Contains(text, fzSecret) || strings.Contains(text, "s3cret") {
		t.Fatalf("tool result leaks infrastructure detail: %q", text)
	}
	if len(reads.calls) > 1 {
		t.Fatalf("one tool call made %d reads: %v", len(reads.calls), reads.calls)
	}
	if !res.IsError {
		if len(reads.calls) != 1 {
			t.Fatalf("a successful call made %d reads", len(reads.calls))
		}
		return
	}
	if strings.HasPrefix(text, `validating "arguments"`) { // the SDK's input-schema check: before the handler
		if len(reads.calls) != 0 {
			t.Fatalf("arguments refused (%q) after a read: %v", text, reads.calls)
		}
		return
	}
	for _, slug := range fzSlugs {
		if strings.HasPrefix(text, slug) {
			return
		}
	}
	t.Fatalf("failed tool result %q carries no slug", text)
}

// FuzzCallToolArguments: any JSON arguments to any of the nine read tools never panic the server and never
// leak infrastructure detail; a call is either refused before any read (bad arguments) or ends as a result or a
// slugged tool error after exactly one read.
func FuzzCallToolArguments(f *testing.F) {
	session, reads, names := fzSession(f)
	for i, args := range []string{`{"vendorId":"V-1"}`, `{"vendorId":"V-1","poNumber":"PO-1"}`, `{"vendorId":"V-1","nodeId":"n-1","limit":2}`,
		`{}`, `null`, `[]`, `{"vendorId":1}`, `{"vendorId":"V-1","limit":-1}`, `{"vendorId":"V-1","createdAfter":"nope"}`, `{"vendorId":"V-1","extra":true}`} {
		f.Add(uint8(i), []byte(args), uint8(i))
	}
	f.Fuzz(func(t *testing.T, tool uint8, args []byte, sel uint8) {
		if !json.Valid(args) {
			t.Skip()
		}
		reads.reset(sel)
		res, err := session.CallTool(context.Background(), &sdk.CallToolParams{Name: names[int(tool)%len(names)], Arguments: json.RawMessage(args)})
		fzCheckResult(t, res, err, reads)
	})
}

// FuzzPollToolQuery: the two poll tools refuse a createdAfter that is not RFC 3339 and a negative limit as
// validation-failed before any read, and otherwise pass the vendor, node, token, limit and moment to the read
// exactly as given.
func FuzzPollToolQuery(f *testing.F) {
	session, reads, _ := fzSession(f)
	f.Add(true, "V-1", "n-1", "2026-10-01T00:00:00Z", "tok", 50, uint8(0))
	f.Add(false, "V-1", "", "2026-10-01", "", 0, uint8(0))
	f.Add(true, "V-1", "", "", "", -1, uint8(0))
	f.Add(false, "V-1", "n\u0000", "", "x y", 500, uint8(6))
	f.Fuzz(func(t *testing.T, orders bool, vendorID, nodeID, createdAfter, token string, limit int, sel uint8) {
		for _, v := range []string{vendorID, nodeID, createdAfter, token} {
			if !utf8.ValidString(v) { // JSON cannot carry it: the client would send U+FFFD instead
				t.Skip()
			}
		}
		args := map[string]any{"vendorId": vendorID, "nodeId": nodeID, "createdAfter": createdAfter, "nextToken": token, "limit": limit}
		name := "poll_inbound_shipments"
		if orders {
			name = "poll_purchase_orders"
		}
		reads.reset(sel)
		res, err := session.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
		fzCheckResult(t, res, err, reads)
		if err != nil {
			return
		}
		fzCheckPoll(t, res, reads, orders, [4]string{vendorID, nodeID, createdAfter, token}, limit)
	})
}

// fzCheckPoll: a createdAfter that is not RFC 3339 or a negative limit is refused before any read; anything
// else reaches the read exactly as given.
func fzCheckPoll(t *testing.T, res *sdk.CallToolResult, reads *fzReads, orders bool, in [4]string, limit int) {
	t.Helper()
	createdAfter := in[2]
	moment, perr := time.Parse(time.RFC3339, createdAfter)
	if (createdAfter != "" && perr != nil) || limit < 0 {
		text := fzText(res)
		refused := strings.HasPrefix(text, "validation-failed:") || strings.HasPrefix(text, `validating "arguments"`)
		if !res.IsError || len(reads.calls) != 0 || !refused {
			t.Fatalf("createdAfter %q limit %d must be refused before any read: error=%v text=%q calls=%v", createdAfter, limit, res.IsError, text, reads.calls)
		}
		return
	}
	if len(reads.calls) != 1 {
		t.Fatalf("a valid query made %d reads", len(reads.calls))
	}
	fzCheckForwarded(t, reads, orders, in, limit, moment)
}

func fzCheckForwarded(t *testing.T, reads *fzReads, orders bool, in [4]string, limit int, moment time.Time) {
	t.Helper()
	gotVendor, gotNode, gotToken, gotLimit, gotAfter := fzPassed(orders, reads)
	if gotVendor != in[0] || gotNode != in[1] || gotToken != in[3] || gotLimit != limit || (in[2] == "") != (gotAfter == nil) {
		t.Fatalf("query changed on the way: got %q %q %q %d %v", gotVendor, gotNode, gotToken, gotLimit, gotAfter)
	}
	if gotAfter != nil && !gotAfter.Equal(moment) {
		t.Fatalf("createdAfter %q became %v", in[2], gotAfter)
	}
}

func fzPassed(orders bool, r *fzReads) (vendorID, nodeID, token string, limit int, after *time.Time) {
	if orders {
		q := r.poll[0]
		return q.VendorID, q.NodeID, q.NextToken, q.Limit, q.CreatedAfter
	}
	q := r.inb[0]
	return q.VendorID, q.NodeID, q.NextToken, q.Limit, q.CreatedAfter
}
