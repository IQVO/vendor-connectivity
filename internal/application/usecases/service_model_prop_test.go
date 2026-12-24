package usecases_test

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/adapters/kafka/cloudevents"
	kafkaout "github.com/claudioed/vendor-connectivity/internal/adapters/outbound/kafka"
	"github.com/claudioed/vendor-connectivity/internal/adapters/outbound/memory"
	"github.com/claudioed/vendor-connectivity/internal/application/requests"
	"github.com/claudioed/vendor-connectivity/internal/application/usecases"
	"github.com/claudioed/vendor-connectivity/internal/domain/purchaseorder"
	"github.com/claudioed/vendor-connectivity/internal/domain/submission"
)

// The CloudEvents types the service model expects, written out (com.retailnetwork.<tier>.<context>.<entity>.<EventName>).
const (
	smTypePrefix   = "com.retailnetwork.partner.vendor-connectivity."
	smIssued       = smTypePrefix + "purchaseorder.PurchaseOrderIssued"
	smAccepted     = smTypePrefix + "purchaseorder.PurchaseOrderAccepted"
	smRejected     = smTypePrefix + "purchaseorder.PurchaseOrderRejected"
	smExpired      = smTypePrefix + "purchaseorder.PurchaseOrderExpired"
	smCancelled    = smTypePrefix + "purchaseorder.PurchaseOrderCancelled"
	smCancelRefuse = smTypePrefix + "purchaseorder.PurchaseOrderCancelRefused"
	smShipped      = smTypePrefix + "purchaseorder.VendorShipmentConfirmed"
	smProcessed    = smTypePrefix + "submission.SubmissionProcessed"
	smSuspended    = smTypePrefix + "vendoraccount.VendorSuspended"
	smReinstated   = smTypePrefix + "vendoraccount.VendorReinstated"
	smAckWindow    = 240 * time.Minute
	smShipByAfter  = 30 * time.Hour
)

// smOrder is the model of one purchase order of the service: its state and what the vendor did.
type smOrder struct {
	po       string
	st       purchaseorder.State
	decision string // the acknowledgement decision held from ACK_PROCESSING on
	pending  bool   // a cancel request deferred while ACK_PROCESSING
	refused  bool   // the one PurchaseOrderCancelRefused was published
	labels   []int  // packages holding a label, ascending
	ackBy    time.Time
}

// smSub is a PROCESSING submission of the model.
type smSub struct {
	tx, po string
	kind   submission.Kind
}

// smModel is the oracle of the order lifecycle through the use cases (ADR 0002, 0017, A1, A19, G30):
// orders by assignment, the PROCESSING submissions, whether V-1 may write, and the CloudEvents each
// subject must have published, in order.
type smModel struct {
	orders     map[string]*smOrder
	subs       []smSub
	active     bool
	events     map[string][]string
	txSeen     map[string]bool
	labelCalls int
}

type smHarness struct {
	ctx    context.Context
	store  *memory.Store
	svc    *usecases.Service
	clock  *memory.Clock
	ship   *memory.ShippingTracking
	rand   *memory.ScriptedRandom
	enc    *kafkaout.Encoder
	m      smModel
	nextID int
	seen   int
	got    map[string][]string
	last   func() error // the last consumed event, for a redelivery with the same CloudEvents id
	cov    *modelCoverage
}

func smRig(t *rapid.T, cov *modelCoverage) *smHarness {
	s := memory.NewStore()
	h := &smHarness{ctx: context.Background(), store: s, clock: memory.NewClock(t0), ship: &memory.ShippingTracking{}, rand: memory.NewScriptedRandom(),
		m: smModel{orders: map[string]*smOrder{}, active: true, events: map[string][]string{}, txSeen: map[string]bool{}}, got: map[string][]string{}, cov: cov}
	ids := 0
	h.enc = &kafkaout.Encoder{NewID: func() string { ids++; return fmt.Sprintf("ce-%d", ids) }}
	h.svc = usecases.New(usecases.Deps{
		UoW: s.UnitOfWork(), Vendors: s.Vendors(), Orders: s.Orders(), Submissions: s.Submissions(), Nodes: s.Nodes(), Listings: s.Listings(),
		Shipments: s.Shipments(), Packaging: s.Packaging(), Advices: s.Advices(), Outbox: s.Outbox(), Inbox: s.Inbox(), Clock: h.clock,
		IDs: &memory.SequentialIDs{}, Random: h.rand, NodeTopology: &memory.NodeTopology{}, Offers: &memory.OfferAvailability{}, Shipping: h.ship,
		Performance: &memory.NodePerformance{},
	}, usecases.Config{Knobs: usecases.Knobs{TxFailureRate: 0.5}, Logger: slog.New(slog.DiscardHandler)})
	for _, v := range []string{"V-1", "V-2"} {
		if _, _, err := h.svc.OnboardVendor(h.ctx, requests.OnboardVendor{VendorID: v, Name: "Vendor " + v, AckWindowMinutes: int(smAckWindow / time.Minute)}); err != nil {
			t.Fatalf("onboard %s: %v", v, err)
		}
	}
	if err := h.svc.OnNodeRegistered(h.ctx, h.eventID(), "NodeRegistered", requests.NodeRegisteredFacts{NodeID: "n-1", NodeType: "FULFILLMENT_CENTER",
		Subtype: "SORTABLE", Operator: "VENDOR", VendorID: "V-1", VendorNodeCode: "code-n-1", RegionID: "r-1", Timezone: "UTC"}); err != nil {
		t.Fatalf("node: %v", err)
	}
	h.seen = len(s.Outbox().Events()) // the two VendorOnboarded are the setup, not the model's business
	return h
}

func (h *smHarness) eventID() string {
	h.nextID++
	return fmt.Sprintf("evt-%d", h.nextID)
}

func (h *smHarness) publish(subject, typ string) {
	h.m.events[subject] = append(h.m.events[subject], typ)
}

// order returns the model order of an assignment, or nil before its release.
func (h *smHarness) order(a string) *smOrder { return h.m.orders[a] }

func smPO(a string) string { return string(purchaseorder.NumberFor(a, 1)) }

func smPick(t *rapid.T) string {
	return rapid.SampledFrom([]string{"asg-1", "asg-2", "asg-3"}).Draw(t, "assignment")
}

// decodeNew tees every new outbox event through the real Kafka encoder and cloudevents.Decode and
// records the type per subject as a consumer would see it on the wire.
func (h *smHarness) decodeNew(t *rapid.T) {
	evs := h.store.Outbox().Events()
	for _, ev := range evs[h.seen:] {
		msgs, err := h.enc.Encode(ev)
		if err != nil {
			t.Fatalf("encode %s: %v", ev.EventName(), err)
		}
		for _, msg := range msgs {
			e, err := cloudevents.Decode(msg.Value)
			if err != nil || e.SpecVersion() != "1.0" || e.Source() != "/retailnetwork/vendor-connectivity" || e.ID() != msg.EventID || e.Subject() != string(msg.Key) {
				t.Fatalf("%s on %s is not a CloudEvents 1.0 event of this source: %v (%+v)", ev.EventName(), msg.Topic, err, e)
			}
			h.got[e.Subject()] = append(h.got[e.Subject()], e.Type())
		}
	}
	h.seen = len(evs)
}

// check runs after every action: the published CloudEvents per subject, every order's view and the
// PROCESSING submissions match the model.
func (h *smHarness) check(t *rapid.T) {
	h.decodeNew(t)
	if !reflect.DeepEqual(h.got, h.m.events) {
		t.Fatalf("published CloudEvents per subject\n got %v\nwant %v", h.got, h.m.events)
	}
	for a, o := range h.m.orders {
		h.checkOrder(t, a, o)
		h.cov.reached(string(o.st))
		if o.pending {
			h.cov.reached("ACK_PROCESSING+pending")
		}
	}
	if !h.m.active {
		h.cov.reached("vendor:SUSPENDED")
	}
	for _, s := range h.m.subs {
		v, err := h.svc.GetTransaction(h.ctx, "V-1", s.tx)
		if err != nil || v.Status != string(submission.Processing) || v.Kind != string(s.kind) || v.PONumber != s.po {
			t.Fatalf("transaction %s = %+v, %v; want PROCESSING %s of %s", s.tx, v, err, s.kind, s.po)
		}
	}
	if len(h.ship.Calls) != h.m.labelCalls {
		t.Fatalf("shipping-and-tracking was called %d times, model %d", len(h.ship.Calls), h.m.labelCalls)
	}
}

func (h *smHarness) checkOrder(t *rapid.T, a string, o *smOrder) {
	v, err := h.svc.GetPurchaseOrder(h.ctx, "V-1", o.po)
	if err != nil {
		t.Fatalf("order of %s: %v", a, err)
	}
	var pkgs []int
	for _, l := range v.Labels {
		if l.LabelRef != fmt.Sprintf("lbl-%s-%d", o.po, l.PackageNo) || l.TrackingNumber != smTrack(o.po, l.PackageNo) {
			t.Fatalf("label %+v of %s is not the one shipping-and-tracking issued", l, o.po)
		}
		pkgs = append(pkgs, l.PackageNo)
	}
	visible := o.st == purchaseorder.Accepted || o.st == purchaseorder.Rejected || o.st == purchaseorder.ShipmentProcessing || o.st == purchaseorder.Shipped
	if v.State != string(o.st) || !slices.Equal(pkgs, o.labels) || (v.Acknowledgement != nil) != visible ||
		(visible && v.Acknowledgement.Decision != o.decision) || !v.AckBy.Equal(o.ackBy) {
		t.Fatalf("order of %s = %+v; model %+v", a, v, *o)
	}
}

func smTrack(po string, pkg int) string { return fmt.Sprintf("TRK-%s-%d", po, pkg) }

func runServiceModel(t *rapid.T, cov *modelCoverage) {
	h := smRig(t, cov)
	cov.repeat(t, map[string]func(*rapid.T){
		"release": h.release, "redeliver": h.redeliver, "cancelRequest": h.cancelRequest, "sourcingCancel": h.sourcingCancel,
		"ack": h.ack, "process": h.process, "label": h.label, "ship": h.shipConfirm, "expire": h.expire,
		"suspend": h.suspend, "reinstate": h.reinstate,
		// advance runs the next legal use case of one order's happy path through the same checked
		// helpers, weighted three times so SHIPPED and the answered deferred cancel are reached.
		"advance": h.advance, "advance2": h.advance, "advance3": h.advance,
	}, h.check, func() string { return "steps" })
}

// TestServiceOrderLifecycleModelProp drives the order use cases (IssueOnRelease, AnswerCancelRequest,
// CancelOnSourcingCancel, SubmitAcknowledgement, ProcessDueSubmissions with the failure knob,
// RequestLabel, SubmitShipmentConfirmation, ExpireUnacknowledged, Suspend/ReinstateVendor) over the
// in-memory adapters against an independent model. Idempotency: a redelivered CloudEvents id and a
// re-release of the same assignment+releaseNo change nothing and publish nothing (A1); a label
// re-request answers the stored labels without calling shipping-and-tracking again, with the
// deterministic Idempotency-Key per package (A19). Every refusal is the documented error and leaves
// no submission. The CloudEvents published (through the real Kafka encoder and cloudevents.Decode)
// match the model per subject: type, subject and count, in order.
func TestServiceOrderLifecycleModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runServiceModel(t, nil) })
}

// TestServiceOrderLifecycleModelPropCoverage: the generator reaches every order state and every
// outcome. Three rapid.Check runs are pooled: SHIPPED is six use cases deep.
func TestServiceOrderLifecycleModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	for range 3 {
		rapid.Check(t, func(t *rapid.T) { runServiceModel(t, cov) })
	}
	cov.require(t, smOutcomes, string(purchaseorder.Issued), string(purchaseorder.AckProcessing), string(purchaseorder.Accepted),
		string(purchaseorder.Rejected), string(purchaseorder.Expired), string(purchaseorder.ShipmentProcessing), string(purchaseorder.Shipped),
		string(purchaseorder.Cancelled), "ACK_PROCESSING+pending", "vendor:SUSPENDED")
}
