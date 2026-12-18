package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	kafkago "github.com/segmentio/kafka-go"

	"github.com/claudioed/vendor-connectivity/internal/adapters/outbound/memory"
	"github.com/claudioed/vendor-connectivity/internal/application/ports"
	"github.com/claudioed/vendor-connectivity/internal/application/requests"
	"github.com/claudioed/vendor-connectivity/internal/application/usecases"
)

// fzDLQ accepts every dead letter: the consumer under fuzz never loses a message to a broker error.
type fzDLQ struct{}

func (fzDLQ) WriteMessages(context.Context, ...kafkago.Message) error { return nil }
func (fzDLQ) Close() error                                            { return nil }

// fzConsumer is one Consumer over the real use cases on the in-memory doubles (vendor V-1 and its node
// n-1 are known), with the handlers of EVERY consumed topic, so one fuzz target covers the five
// consumers' decoders and the use cases behind them. The dead-letter writer is set, so a payload that
// can never be applied surfaces as errPoison (the run loop dead-letters it) instead of nil.
func fzConsumer(tb testing.TB) *Consumer {
	tb.Helper()
	s := memory.NewStore()
	svc := usecases.New(usecases.Deps{
		UoW: s.UnitOfWork(), Vendors: s.Vendors(), Orders: s.Orders(), Submissions: s.Submissions(), Nodes: s.Nodes(), Listings: s.Listings(),
		Shipments: s.Shipments(), Packaging: s.Packaging(), Advices: s.Advices(), Outbox: s.Outbox(), Inbox: s.Inbox(),
		Clock: memory.NewClock(time.Date(2026, 10, 22, 13, 0, 0, 0, time.UTC)), IDs: &memory.SequentialIDs{}, Random: memory.NewScriptedRandom(),
		NodeTopology: &memory.NodeTopology{}, Offers: &memory.OfferAvailability{}, Shipping: &memory.ShippingTracking{}, Performance: &memory.NodePerformance{},
	}, usecases.Config{Logger: quietLogger()})
	ctx := context.Background()
	if _, _, err := svc.OnboardVendor(ctx, requests.OnboardVendor{VendorID: "V-1", Name: "Carrier A", AckWindowMinutes: 240}); err != nil {
		tb.Fatal(err)
	}
	if err := svc.OnNodeRegistered(ctx, "ev-seed", TypeNodeRegistered, requests.NodeRegisteredFacts{NodeID: "n-1", NodeType: "FULFILLMENT_CENTER",
		Subtype: "SORTABLE", Operator: "VENDOR", VendorID: "V-1", VendorNodeCode: "S-1", RegionID: "r-1", Timezone: "America/Sao_Paulo"}); err != nil {
		tb.Fatal(err)
	}
	handlers := map[string]HandlerFunc{}
	for _, m := range []map[string]HandlerFunc{NodeHandlers(svc), ListingHandlers(svc), SourcingHandlers(svc, quietLogger()),
		InboundHandlers(svc), PackagingHandlers(svc), CustomerReturnsHandlers(svc)} {
		for k, v := range m {
			handlers[k] = v
		}
	}
	return &Consumer{Name: "fuzz", Topic: "src", Handlers: handlers, Logger: quietLogger(), DLQ: fzDLQ{}}
}

// fzTypes are every consumed type (sorted for a stable index) plus one this context does not consume.
var fzTypes = []string{
	TypeNodeRegistered, TypeProfileDeclared, TypeNodeActivated, TypeNodeSuspended, TypeNodeRetired, TypeListingCreated,
	TypeReleasedToNode, TypeFulfillmentCancl, TypeReleaseWithdrawn, TypeCancelRequested,
	TypeShipmentLabelled, TypeShipmentShipped, TypeShipmentReceived, TypePackagingDeclared, TypePackLevelRetired,
	typePackagingDeclaredCommerce, typePackLevelRetiredCommerce,
	TypeReturnAuthorized, TypeReturnLabelled, TypeReturnCancelled,
	"com.retailnetwork.logistics.somebody.else.Unrelated",
}

func fzTypeIndex(typ string) uint8 {
	for i, t := range fzTypes {
		if t == typ {
			return uint8(i)
		}
	}
	panic("unknown type " + typ)
}

// fzEnvelope wraps data in a valid CloudEvents 1.0 structured-mode envelope.
func fzEnvelope(typ, id string, data []byte) ([]byte, bool) {
	env := map[string]any{"specversion": "1.0", "id": id, "source": "/fuzz", "type": typ, "subject": "s-1",
		"time": "2026-10-22T13:00:00Z", "datacontenttype": "application/json"}
	if json.Valid(data) {
		env["data"] = json.RawMessage(data)
	} else {
		env["data"] = string(data)
	}
	raw, err := json.Marshal(env)
	return raw, err == nil
}

// fzAllowed is the outcome contract of HandleMessage with never-failing infrastructure: nil (applied, or a
// deterministic problem logged and skipped) or errPoison (dead-lettered at once). The ONE retryable error a
// valid message can legitimately produce is ports.ErrNodeNotKnown: a release for a node VendorNodeView has
// not seen yet is retried with backoff and dead-lettered after the last attempt (A4, see PBT.md Observation 1).
func fzAllowed(typ string, err error) bool {
	return err == nil || errors.Is(err, errPoison) || (typ == TypeReleasedToNode && errors.Is(err, ports.ErrNodeNotKnown))
}

// FuzzConsumersHandleEventData: a well-formed CloudEvents 1.0 envelope around ANY data payload, of any
// consumed type, never panics and ends as nil, a dead-letter, or (for a release) the retryable ErrNodeNotKnown.
// A message applied once is a no-op the second time (inbox idempotency).
func FuzzConsumersHandleEventData(f *testing.F) {
	seeds := []struct {
		typ  string
		data string
	}{
		{TypeNodeRegistered, `{"nodeId":"n-2","nodeType":"FULFILLMENT_CENTER","subtype":"SORTABLE","operator":"VENDOR","vendorId":"V-1","vendorNodeCode":"S-2","regionId":"r","timezone":"UTC"}`},
		{TypeProfileDeclared, `{"nodeId":"n-1","profileRevision":2,"handlingTimeMinutes":30}`},
		{TypeNodeActivated, `{"nodeId":"n-1"}`},
		{TypeNodeRetired, `{"nodeId":"n-1"}`},
		{TypeListingCreated, `{"listingId":"l-1","catalogItemId":"c-1","nodeId":"n-1"}`},
		{TypeReleasedToNode, `{"assignmentId":"a-1","releaseNo":1,"orderId":"o-1","groupNo":1,"nodeId":"n-1","requiredShipBy":"2026-10-23T10:00:00Z","tier":"NEXT_DAY","lines":[{"listingId":"l-1","quantity":2}]}`},
		{TypeReleasedToNode, `{"assignmentId":"a-2","releaseNo":1,"orderId":"o-1","groupNo":1,"nodeId":"n-unknown","requiredShipBy":"2026-10-23T10:00:00Z","tier":"NEXT_DAY","lines":[{"listingId":"l-1","quantity":2}]}`},
		{TypeFulfillmentCancl, `{"assignmentId":"a-1","reason":"gone"}`},
		{TypeReleaseWithdrawn, `{"assignmentId":"a-1","releaseNo":1,"reason":"withdrawn"}`},
		{TypeCancelRequested, `{"assignmentId":"a-1","releaseNo":1,"reason":"asked"}`},
		{TypeShipmentLabelled, `{"shipmentId":"s-1","planId":"p-1","sellerId":"se-1","nodeId":"n-1","cartons":[{"sscc":"1","kind":"CARTON","contents":[{"catalogItemId":"c-1","gtin":"1","qtyEaches":1}],"dimsMm":{"l":1,"w":1,"h":1}}]}`},
		{TypeShipmentShipped, `{"shipmentId":"s-1","planId":"p-1","sellerId":"se-1","nodeId":"n-1","shippedAt":"2026-10-22T13:00:00Z"}`},
		{TypeShipmentReceived, `{"shipmentId":"s-1","sellerId":"se-1","nodeId":"n-1","status":"RECEIVED","receivedAt":"2026-10-22T13:00:00Z"}`},
		{TypePackagingDeclared, `{"catalogItemId":"c-1","level":"EACH","gtin":"1","unitsPerPack":1}`},
		{typePackLevelRetiredCommerce, `{"catalogItemId":"c-1","level":"EACH","gtin":"1"}`},
		{TypeReturnAuthorized, `{"authorizationId":"r-1","orderId":"o-1","groupNo":1,"disposition":"ORIGIN_NODE","method":"MAIL","originNodeId":"n-1","lines":[{"lineNo":1,"catalogItemId":"c-1","quantity":1}]}`},
		{TypeReturnLabelled, `{"authorizationId":"r-1","trackingNumber":"T-1"}`},
		{TypeReturnCancelled, `{"authorizationId":"r-1"}`},
		{TypeNodeSuspended, `null`}, {TypeReleasedToNode, `[]`}, {TypeListingCreated, `"x"`}, {TypeReleasedToNode, `{"releaseNo":"x"}`}, {TypeNodeRegistered, `{"nodeId":12}`},
	}
	for _, s := range seeds {
		f.Add(fzTypeIndex(s.typ), "ev-1", []byte(s.data))
	}
	f.Fuzz(func(t *testing.T, typeIdx uint8, id string, data []byte) {
		typ := fzTypes[int(typeIdx)%len(fzTypes)]
		raw, ok := fzEnvelope(typ, id, data)
		if !ok {
			t.Skip()
		}
		c := fzConsumer(t)
		err := c.HandleMessage(context.Background(), raw)
		if !fzAllowed(typ, err) {
			t.Fatalf("HandleMessage(%s) returned %v (data %q)", typ, err, data)
		}
		if err == nil {
			if again := c.HandleMessage(context.Background(), raw); again != nil {
				t.Fatalf("a redelivered message that applied once returned %v the second time", again)
			}
		}
	})
}

// FuzzConsumersHandleRawMessage: ANY bytes on the topic never panic the consumer and never make it return an
// error (a message that is not a CloudEvent is logged and skipped, so the partition is never blocked).
func FuzzConsumersHandleRawMessage(f *testing.F) {
	for _, s := range []string{`{}`, `not json`, `{"specversion":"1.0"}`, `{"specversion":"0.3","id":"1","source":"/s","type":"t"}`, `null`, "\x00\xff{", ``} {
		f.Add([]byte(s))
	}
	c := fzConsumer(f)
	f.Fuzz(func(t *testing.T, raw []byte) {
		if err := c.HandleMessage(context.Background(), raw); err != nil {
			t.Fatalf("HandleMessage returned %v for raw %q", err, raw)
		}
	})
}
