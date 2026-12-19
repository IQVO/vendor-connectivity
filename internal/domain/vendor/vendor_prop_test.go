package vendor

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

var propNow = time.Date(2026, 10, 22, 13, 0, 0, 0, time.UTC)

// accountHarness holds a VendorAccount and its model: the state, the version and the suspension
// reason, advanced by the rules in the package doc (a repeated command is a no-op without event).
type accountHarness struct {
	a      *Account
	active bool
	ver    int64
	reason string
}

func (h *accountHarness) suspend(t *rapid.T) {
	reason := rapid.SampledFrom([]string{"", "fraud review", " padded ", "ok"}).Draw(t, "reason")
	evs, err := h.a.Suspend(reason, propNow.Add(time.Hour))
	switch {
	case !h.active: // already suspended: no-op, whatever the reason
		if err != nil || len(evs) != 0 {
			t.Fatalf("suspending a suspended account: %v, %d events", err, len(evs))
		}
	case reason == " padded ":
		if !errors.Is(err, shared.ErrValidation) {
			t.Fatalf("an untrimmed reason: %v", err)
		}
	default:
		if err != nil || len(evs) != 1 {
			t.Fatalf("suspend: %v, %d events", err, len(evs))
		}
		h.active, h.reason = false, reason
		h.ver++
	}
}

func (h *accountHarness) reinstate(t *rapid.T) {
	evs, err := h.a.Reinstate(propNow.Add(2 * time.Hour))
	if err != nil {
		t.Fatalf("reinstate: %v", err)
	}
	if h.active {
		if len(evs) != 0 {
			t.Fatal("reinstating an active account raised an event")
		}
		return
	}
	if len(evs) != 1 {
		t.Fatalf("reinstate raised %d events", len(evs))
	}
	h.active, h.reason = true, ""
	h.ver++
}

func (h *accountHarness) check(t *rapid.T) {
	if (h.a.State() == Active) != h.active || h.a.Version() != h.ver {
		t.Fatalf("account %s v%d, model active=%v v%d", h.a.State(), h.a.Version(), h.active, h.ver)
	}
	if err := h.a.EnsureActive(); (err == nil) != h.active || (err != nil && !errors.Is(err, ErrVendorSuspended)) {
		t.Fatalf("EnsureActive = %v with active=%v", err, h.active)
	}
	snap := h.a.Snapshot()
	if snap.SuspendReason != h.reason {
		t.Fatalf("reason %q, model %q", snap.SuspendReason, h.reason)
	}
	back, err := Restore(snap)
	if err != nil || !reflect.DeepEqual(back.Snapshot(), snap) {
		t.Fatalf("Restore(Snapshot()) = %+v, %v; want %+v", back, err, snap)
	}
}

// TestVendorAccountLifecycleProp: Suspend/Reinstate against the model; only a real change bumps the
// version once and raises one event; every reachable state round-trips through Snapshot/Restore.
func TestVendorAccountLifecycleProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a, evs, err := Onboard(NewAccount{ID: "V-1", Name: "Carrier A", AckWindowMinutes: rapid.IntRange(MinAckWindowMinutes, MaxAckWindowMinutes).Draw(t, "window")}, propNow)
		if err != nil || len(evs) != 1 {
			t.Fatalf("onboard: %v, %d events", err, len(evs))
		}
		h := &accountHarness{a: a, active: true, ver: 1}
		t.Repeat(map[string]func(*rapid.T){"suspend": h.suspend, "reinstate": h.reinstate, "": h.check})
	})
}

// TestOnboardAckWindowBoundsProp: the acknowledgement window is accepted exactly between 1h and 24h.
func TestOnboardAckWindowBoundsProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := rapid.IntRange(-100, 2000).Draw(t, "window")
		a, _, err := Onboard(NewAccount{ID: "V-1", Name: "Carrier A", AckWindowMinutes: w}, propNow)
		inRange := w >= 60 && w <= 1440
		if inRange != (err == nil) {
			t.Fatalf("window %d min: err = %v", w, err)
		}
		if err == nil && a.AckWindow() != time.Duration(w)*time.Minute {
			t.Fatalf("AckWindow = %v for %d min", a.AckWindow(), w)
		}
		if err != nil && !errors.Is(err, ErrAckWindowOutOfRange) {
			t.Fatalf("an out-of-range window is %v", err)
		}
	})
}
