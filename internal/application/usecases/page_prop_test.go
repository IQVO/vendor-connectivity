package usecases_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/adapters/outbound/memory"
	"github.com/claudioed/vendor-connectivity/internal/application/ports"
	"github.com/claudioed/vendor-connectivity/internal/application/requests"
	"github.com/claudioed/vendor-connectivity/internal/application/usecases"
	"github.com/claudioed/vendor-connectivity/internal/domain/purchaseorder"
)

// propService is a Service over the memory doubles with vendors V-1 (nodes n-1, n-2) and V-2 (node n-3).
func propService(t *rapid.T) (*usecases.Service, *memory.Clock) {
	s := memory.NewStore()
	clock := memory.NewClock(t0)
	svc := usecases.New(usecases.Deps{
		UoW: s.UnitOfWork(), Vendors: s.Vendors(), Orders: s.Orders(), Submissions: s.Submissions(), Nodes: s.Nodes(), Listings: s.Listings(),
		Shipments: s.Shipments(), Packaging: s.Packaging(), Advices: s.Advices(), Outbox: s.Outbox(), Inbox: s.Inbox(), Clock: clock,
		IDs: &memory.SequentialIDs{}, Random: memory.NewScriptedRandom(), NodeTopology: &memory.NodeTopology{}, Offers: &memory.OfferAvailability{},
		Shipping: &memory.ShippingTracking{}, Performance: &memory.NodePerformance{},
	}, usecases.Config{})
	ctx := context.Background()
	for vendor, nodes := range map[string][]string{"V-1": {"n-1", "n-2"}, "V-2": {"n-3"}} {
		if _, _, err := svc.OnboardVendor(ctx, requests.OnboardVendor{VendorID: vendor, Name: "Carrier " + vendor, AckWindowMinutes: 240}); err != nil {
			t.Fatalf("onboard: %v", err)
		}
		for _, n := range nodes {
			if err := svc.OnNodeRegistered(ctx, "reg-"+n, "NodeRegistered", requests.NodeRegisteredFacts{NodeID: n, NodeType: "FULFILLMENT_CENTER", Subtype: "SORTABLE",
				Operator: "VENDOR", VendorID: vendor, VendorNodeCode: "code-" + n, RegionID: "r-1", Timezone: "UTC"}); err != nil {
				t.Fatalf("node: %v", err)
			}
		}
	}
	return svc, clock
}

type propOrder struct {
	po     string
	vendor string
	node   string
	at     time.Time
}

// propIssueOrders releases 0..14 assignments to random nodes at non-decreasing instants (a gap of 0 is a
// timestamp tie) and returns what was issued.
func propIssueOrders(t *rapid.T, svc *usecases.Service, clock *memory.Clock) []propOrder {
	var all []propOrder
	for i := range rapid.IntRange(0, 14).Draw(t, "orders") {
		node := rapid.SampledFrom([]string{"n-1", "n-1", "n-2", "n-3"}).Draw(t, "node")
		clock.Set(clock.Now().Add(time.Duration(rapid.IntRange(0, 2).Draw(t, "gapMin")) * time.Minute))
		asg := fmt.Sprintf("asg-%d", i)
		err := svc.IssueOnRelease(context.Background(), "rel-"+asg, "FulfillmentReleasedToNode", requests.ReleasedToNode{AssignmentID: asg, ReleaseNo: 1, OrderID: "ord-" + asg,
			GroupNo: 1, NodeID: node, RequiredShipBy: t0.Add(72 * time.Hour), Tier: "NEXT_DAY", Lines: []requests.ReleasedLine{{ListingID: "lst-1", Quantity: 1}}})
		if err != nil {
			t.Fatalf("issue: %v", err)
		}
		vendor := "V-1"
		if node == "n-3" {
			vendor = "V-2"
		}
		all = append(all, propOrder{string(purchaseorder.NumberFor(asg, 1)), vendor, node, clock.Now()})
	}
	return all
}

// propWant is the oracle: the vendor's (optionally one node's) orders, oldest first, poNumber on ties.
func propWant(all []propOrder, vendor, node string) []string {
	var want []propOrder
	for _, o := range all {
		if o.vendor == vendor && (node == "" || o.node == node) {
			want = append(want, o)
		}
	}
	slices.SortFunc(want, func(a, b propOrder) int {
		return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.po, b.po))
	})
	out := make([]string, len(want))
	for i, o := range want {
		out[i] = o.po
	}
	return out
}

// propWalk follows nextToken to the end and returns every poNumber and the first token seen.
func propWalk(t *rapid.T, svc *usecases.Service, vendor, node string, limit, maxPages int) (got []string, firstToken string) {
	token := ""
	for pages := 0; ; pages++ {
		if pages > maxPages {
			t.Fatalf("pagination does not terminate after %d pages", pages)
		}
		page, err := svc.PollPurchaseOrders(context.Background(), requests.PollQuery{VendorID: vendor, NodeID: node, Limit: limit, NextToken: token})
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		if len(page.PurchaseOrders) > limit {
			t.Fatalf("page %d has %d orders, limit %d", pages, len(page.PurchaseOrders), limit)
		}
		for _, o := range page.PurchaseOrders {
			got = append(got, o.PONumber)
		}
		if page.NextToken == "" {
			return got, firstToken
		}
		if len(page.PurchaseOrders) != limit {
			t.Fatalf("a short page (%d of %d) carries a token", len(page.PurchaseOrders), limit)
		}
		if firstToken == "" {
			firstToken = page.NextToken
		}
		token = page.NextToken
	}
}

// TestPollPurchaseOrdersPaginationProp: following nextToken with any page size visits every order of the
// vendor (optionally of one node) exactly once, oldest first with the poNumber breaking ties, in pages of at
// most the limit; the last page, and only it, carries no token; and a token is refused for another vendor.
func TestPollPurchaseOrdersPaginationProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		svc, clock := propService(t)
		all := propIssueOrders(t, svc, clock)
		vendor := rapid.SampledFrom([]string{"V-1", "V-2"}).Draw(t, "vendor")
		node := ""
		if vendor == "V-1" {
			node = rapid.SampledFrom([]string{"", "n-1", "n-2"}).Draw(t, "nodeFilter")
		}
		want := propWant(all, vendor, node)
		got, firstToken := propWalk(t, svc, vendor, node, rapid.IntRange(1, 6).Draw(t, "limit"), len(all)+1)
		if !slices.Equal(got, want) {
			t.Fatalf("pages returned %v, want %v (oldest first, poNumber on ties)", got, want)
		}
		if firstToken != "" {
			other := map[string]string{"V-1": "V-2", "V-2": "V-1"}[vendor]
			if _, err := svc.PollPurchaseOrders(context.Background(), requests.PollQuery{VendorID: other, NextToken: firstToken}); !errors.Is(err, ports.ErrInvalidCursor) {
				t.Fatalf("a token of %s used by %s: %v, want ErrInvalidCursor", vendor, other, err)
			}
		}
	})
}
