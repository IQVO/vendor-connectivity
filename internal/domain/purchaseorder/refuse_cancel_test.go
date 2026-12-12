package purchaseorder

import (
	"errors"
	"testing"
	"time"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

func TestRefuseCancelByState(t *testing.T) {
	refusable := map[State]bool{AckProcessing: true, Accepted: true, ShipmentProcessing: true, Shipped: true}
	for _, st := range allStates {
		p := inState(t, st)
		before := p.Snapshot()
		at := t0.Add(4 * time.Hour)
		evs, err := p.RefuseCancel(at)
		if !refusable[st] {
			if !errors.Is(err, shared.ErrIllegalTransition) || len(evs) != 0 || p.Version() != before.Version || !p.CancelRefusedAt().IsZero() {
				t.Fatalf("%s: want an illegal transition and no change, got %v %v", st, evs, err)
			}
			continue
		}
		if err != nil || p.State() != st || p.Version() != before.Version+1 || !p.CancelRefusedAt().Equal(at) {
			t.Fatalf("%s: refusal not recorded: %v state=%s v=%d at=%v", st, err, p.State(), p.Version(), p.CancelRefusedAt())
		}
		assertEvents(t, evs, PurchaseOrderCancelRefused{Header: shared.Header{Version: p.Version(), At: at}, PONumber: p.Number(),
			AssignmentID: p.AssignmentID(), ReleaseNo: p.ReleaseNo(), State: st, ReasonCode: CancelAfterAcknowledgement})
		assertEventMeta(t, evs[0], "PurchaseOrderCancelRefused", string(p.Number()))
		again, err := p.RefuseCancel(at.Add(time.Minute))
		if err != nil || len(again) != 0 || p.Version() != before.Version+1 || !p.CancelRefusedAt().Equal(at) {
			t.Fatalf("%s: a second refusal must be a silent no-op, got %v %v", st, again, err)
		}
	}
}

func TestCancelRefusedAtSurvivesTheSnapshot(t *testing.T) {
	p := inState(t, Accepted)
	at := t0.Add(5 * time.Hour)
	if _, err := p.RefuseCancel(at.In(time.FixedZone("x", 3600))); err != nil {
		t.Fatal(err)
	}
	s := p.Snapshot()
	if !s.CancelRefusedAt.Equal(at) || s.CancelRefusedAt.Location() != time.UTC {
		t.Fatalf("snapshot lost the refusal: %v", s.CancelRefusedAt)
	}
	q, err := Restore(s)
	if err != nil || !q.CancelRefusedAt().Equal(at) || q.CancelRefusedAt().Location() != time.UTC {
		t.Fatalf("restore lost the refusal: %v %v", q, err)
	}
	if evs, _ := q.RefuseCancel(at.Add(time.Hour)); len(evs) != 0 {
		t.Fatal("a restored refusal must still guard a second one")
	}
}
