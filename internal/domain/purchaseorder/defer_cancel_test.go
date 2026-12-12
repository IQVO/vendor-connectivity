package purchaseorder

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

const pendingReason = "cancel requested: CUSTOMER_REQUEST"

func TestDeferCancelOutsideAckProcessingIsIllegal(t *testing.T) {
	for _, st := range allStates {
		if st == AckProcessing {
			continue
		}
		p := inState(t, st)
		before := p.Version()
		changed, err := p.DeferCancel(pendingReason, t0.Add(time.Hour))
		if !errors.Is(err, shared.ErrIllegalTransition) || changed || p.CancelRequestPending() || p.Version() != before {
			t.Errorf("%s: want an illegal transition and no change, got %v %v", st, changed, err)
		}
	}
}

func TestDeferCancelHoldsTheRequestOnce(t *testing.T) {
	p := inState(t, AckProcessing)
	before := p.Version()
	changed, err := p.DeferCancel(pendingReason, t0.Add(time.Hour))
	if err != nil || !changed || !p.CancelRequestPending() || p.State() != AckProcessing || p.Version() != before+1 || !p.CancelRefusedAt().IsZero() {
		t.Fatalf("the request is held, not answered: %v %v v=%d", changed, err, p.Version())
	}
	again, err := p.DeferCancel(pendingReason, t0.Add(2*time.Hour))
	if err != nil || again || p.Version() != before+1 {
		t.Fatalf("a redelivered request while pending is a no-op: %v %v", again, err)
	}
}

func TestDeferCancelNeedsAValidReason(t *testing.T) {
	p := inState(t, AckProcessing)
	if _, err := p.DeferCancel(" ", t0); !errors.Is(err, shared.ErrValidation) || p.CancelRequestPending() {
		t.Fatalf("a blank reason is invalid: %v", err)
	}
}

func eventNames(evs []shared.Event) []string {
	names := []string{}
	for _, e := range evs {
		names = append(names, e.EventName())
	}
	return names
}

// settleWithPending drives an order to ACK_PROCESSING with decision d, holds a
// cancel request and settles the acknowledgement.
func settleWithPending(t *testing.T, d Decision, success bool, at time.Time) (*PurchaseOrder, []shared.Event) {
	t.Helper()
	p := issue(t)
	reason := RejectReason("")
	if d == Reject {
		reason = OutOfStock
	}
	if _, err := p.SubmitAcknowledgement(fullAck(d, reason, "tx-a"), t0); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DeferCancel(pendingReason, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	before := p.Version()
	evs, err := p.ApplyAckOutcome(success, at)
	if err != nil || p.CancelRequestPending() || p.Version() != before+1 {
		t.Fatalf("settling answers and clears the request in one version bump: %v pending=%v v=%d", err, p.CancelRequestPending(), p.Version())
	}
	if _, err := Restore(p.Snapshot()); err != nil {
		t.Fatalf("a settled order must restore: %v", err)
	}
	return p, evs
}

// TestPendingCancelAnsweredWhenTheAckSettles is the A-VC-R1 table: the held
// request is answered in the same command that settles the acknowledgement.
func TestPendingCancelAnsweredWhenTheAckSettles(t *testing.T) {
	at := t0.Add(3 * time.Hour)
	cases := []struct {
		name     string
		decision Decision
		success  bool
		want     State
		events   []string
	}{
		{"accepted -> refused", Accept, true, Accepted, []string{"PurchaseOrderAccepted", "PurchaseOrderCancelRefused"}},
		{"ack failed -> cancelled", Accept, false, Cancelled, []string{"PurchaseOrderCancelled"}},
		{"rejected -> nothing extra", Reject, true, Rejected, []string{"PurchaseOrderRejected"}},
	}
	for _, tc := range cases {
		p, evs := settleWithPending(t, tc.decision, tc.success, at)
		if p.State() != tc.want || !reflect.DeepEqual(eventNames(evs), tc.events) {
			t.Errorf("%s: state=%s events=%v", tc.name, p.State(), eventNames(evs))
		}
	}
}

func TestPendingCancelRefusedOnAcceptance(t *testing.T) {
	at := t0.Add(3 * time.Hour)
	p, evs := settleWithPending(t, Accept, true, at)
	assertEvents(t, evs[1:], PurchaseOrderCancelRefused{Header: shared.Header{Version: p.Version(), At: at}, PONumber: p.Number(),
		AssignmentID: p.AssignmentID(), ReleaseNo: p.ReleaseNo(), State: Accepted, ReasonCode: CancelAfterAcknowledgement})
	if !p.CancelRefusedAt().Equal(at) {
		t.Fatalf("the refusal is recorded: %v", p.CancelRefusedAt())
	}
	if again, _ := p.RefuseCancel(at.Add(time.Minute)); len(again) != 0 {
		t.Fatal("the refusal is answered once")
	}
}

func TestPendingCancelCancelsWhenTheAckFails(t *testing.T) {
	at := t0.Add(3 * time.Hour)
	p, evs := settleWithPending(t, Accept, false, at)
	assertEvents(t, evs, PurchaseOrderCancelled{Header: shared.Header{Version: p.Version(), At: at}, PONumber: p.Number(),
		AssignmentID: p.AssignmentID(), ReleaseNo: p.ReleaseNo(), Reason: pendingReason})
	if p.CancelReason() != pendingReason || !p.CancelRefusedAt().IsZero() {
		t.Fatalf("reason = %q", p.CancelReason())
	}
}

func TestNoPendingCancelKeepsTheAckOutcome(t *testing.T) {
	p := inState(t, AckProcessing)
	evs, err := p.ApplyAckOutcome(false, t0.Add(time.Hour))
	if err != nil || len(evs) != 0 || p.State() != Issued {
		t.Fatalf("a failed ack without a request returns to ISSUED silently: %v %v %s", evs, err, p.State())
	}
}

func TestPendingCancelSurvivesTheSnapshot(t *testing.T) {
	p := inState(t, AckProcessing)
	at := t0.Add(time.Hour)
	if _, err := p.DeferCancel(pendingReason, at.In(time.FixedZone("x", 3600))); err != nil {
		t.Fatal(err)
	}
	s := p.Snapshot()
	if s.CancelRequest == nil || s.CancelRequest.Reason != pendingReason || !s.CancelRequest.At.Equal(at) || s.CancelRequest.At.Location() != time.UTC {
		t.Fatalf("snapshot lost the pending request: %+v", s.CancelRequest)
	}
	q, err := Restore(s)
	if err != nil || !q.CancelRequestPending() {
		t.Fatalf("restore lost the pending request: %v", err)
	}
	if changed, _ := q.DeferCancel(pendingReason, at.Add(time.Hour)); changed {
		t.Fatal("a restored pending request still guards a second one")
	}
}

func TestRestoreRejectsAMisplacedCancelRequest(t *testing.T) {
	at := t0.Add(time.Hour)
	accepted := inState(t, Accepted).Snapshot()
	accepted.CancelRequest = &CancelRequest{Reason: pendingReason, At: at}
	blank := inState(t, AckProcessing).Snapshot()
	blank.CancelRequest = &CancelRequest{At: at}
	noTime := inState(t, AckProcessing).Snapshot()
	noTime.CancelRequest = &CancelRequest{Reason: pendingReason}
	for i, bad := range []Snapshot{accepted, blank, noTime} {
		if _, err := Restore(bad); err == nil {
			t.Errorf("case %d: restore must reject %+v", i, bad.CancelRequest)
		}
	}
}
