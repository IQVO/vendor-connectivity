package vendor

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

var (
	propNow  = time.Date(2026, 10, 22, 13, 0, 0, 0, time.UTC)
	propZone = time.FixedZone("BRT", -3*60*60)
)

// accountModel is the oracle of a VendorAccount, written from the package doc (ADR 0002, A8): two
// states, a repeated command is a no-op without an event, a suspension keeps its instant and its
// optional reason, every real change is one version step.
type accountModel struct {
	window      int
	active      bool
	ver         int64
	reason      string
	suspendedAt time.Time
}

// accountView is what the getters and the snapshot show; the harness compares it with the model.
type accountView struct {
	ID          ID
	Name        string
	Window      int
	AckWindow   time.Duration
	State       State
	OnboardedAt time.Time
	SuspendedAt time.Time
	Reason      string
	Version     int64
}

type accountHarness struct {
	a     *Account
	m     accountModel
	clock time.Time
	cov   *modelCoverage
}

func viewOf(a *Account) accountView {
	s := a.Snapshot()
	return accountView{ID: a.ID(), Name: a.Name(), Window: a.AckWindowMinutes(), AckWindow: a.AckWindow(), State: a.State(),
		OnboardedAt: s.OnboardedAt, SuspendedAt: s.SuspendedAt, Reason: s.SuspendReason, Version: a.Version()}
}

func (h *accountHarness) want() accountView {
	st := Suspended
	if h.m.active {
		st = Active
	}
	return accountView{ID: "V-1", Name: "Carrier A", Window: h.m.window, AckWindow: time.Duration(h.m.window) * time.Minute, State: st,
		OnboardedAt: propNow, SuspendedAt: h.m.suspendedAt, Reason: h.m.reason, Version: h.m.ver}
}

// tick moves the model clock 0-90 minutes and returns the instant in UTC or in a non-UTC zone.
func (h *accountHarness) tick(t *rapid.T) time.Time {
	h.clock = h.clock.Add(time.Duration(rapid.IntRange(0, 90).Draw(t, "min")) * time.Minute)
	if rapid.Bool().Draw(t, "zoned") {
		return h.clock.In(propZone)
	}
	return h.clock
}

// drawReason draws a suspension reason with the boundary lengths and the shapes ValidTextN refuses.
func drawReason(t *rapid.T) (string, bool) {
	switch rapid.IntRange(0, 6).Draw(t, "reasonKind") {
	case 0:
		return "", true // the reason is optional
	case 1:
		return strings.Repeat("r", MaxReason), true
	case 2:
		return strings.Repeat("r", MaxReason+1), false
	case 3:
		return " padded", false
	case 4:
		return "a\x01b", false
	default:
		return rapid.SampledFrom([]string{"fraud review", "x", "contract ended"}).Draw(t, "reason"), true
	}
}

func (h *accountHarness) suspend(t *rapid.T) {
	reason, valid := drawReason(t)
	now := h.tick(t)
	evs, err := h.a.Suspend(reason, now)
	var want []shared.Event
	switch {
	case !h.m.active: // already suspended: no-op whatever the reason (A8)
		h.cov.ran("noop:suspend")
		if err != nil {
			t.Fatalf("suspending a suspended account: %v", err)
		}
	case !valid:
		h.cov.ran("refused:suspend")
		if !errors.Is(err, shared.ErrValidation) {
			t.Fatalf("reason %q: err = %v, want a validation error", reason, err)
		}
	default:
		h.cov.ran("ok:suspend")
		if err != nil {
			t.Fatalf("suspend(%q): %v", reason, err)
		}
		h.m.active, h.m.reason, h.m.suspendedAt = false, reason, now.UTC()
		h.m.ver++
		want = []shared.Event{VendorSuspended{Header: shared.Header{Version: h.m.ver, At: now.UTC()}, VendorID: "V-1", Reason: reason}}
	}
	if !reflect.DeepEqual(evs, want) {
		t.Fatalf("suspend events %+v, want %+v", evs, want)
	}
}

func (h *accountHarness) reinstate(t *rapid.T) {
	now := h.tick(t)
	evs, err := h.a.Reinstate(now)
	if err != nil {
		t.Fatalf("reinstate: %v", err)
	}
	var want []shared.Event
	if h.m.active {
		h.cov.ran("noop:reinstate")
	} else {
		h.cov.ran("ok:reinstate")
		h.m.active, h.m.reason, h.m.suspendedAt = true, "", time.Time{}
		h.m.ver++
		want = []shared.Event{VendorReinstated{Header: shared.Header{Version: h.m.ver, At: now.UTC()}, VendorID: "V-1"}}
	}
	if !reflect.DeepEqual(evs, want) {
		t.Fatalf("reinstate events %+v, want %+v", evs, want)
	}
}

// ensureActive is the observe command: only an ACTIVE vendor may write (G30).
func (h *accountHarness) ensureActive(t *rapid.T) {
	err := h.a.EnsureActive()
	if h.m.active != (err == nil) || (err != nil && !errors.Is(err, ErrVendorSuspended)) {
		t.Fatalf("EnsureActive = %v, model active=%v", err, h.m.active)
	}
}

// restore reloads the account from its snapshot with every instant re-zoned: the persisted form of
// a reachable state always loads back, in UTC.
func (h *accountHarness) restore(t *rapid.T) {
	s := h.a.Snapshot()
	s.OnboardedAt = s.OnboardedAt.In(propZone)
	if !s.SuspendedAt.IsZero() {
		s.SuspendedAt = s.SuspendedAt.In(propZone)
	}
	back, err := Restore(s)
	if err != nil {
		t.Fatalf("a reachable state does not Restore: %v (%+v)", err, s)
	}
	h.a = back
}

func (h *accountHarness) check(t *rapid.T) {
	if got, want := viewOf(h.a), h.want(); !reflect.DeepEqual(got, want) {
		t.Fatalf("account %+v\nmodel   %+v", got, want)
	}
	back, err := Restore(h.a.Snapshot())
	if err != nil || !reflect.DeepEqual(back.Snapshot(), h.a.Snapshot()) {
		t.Fatalf("Restore(Snapshot()) = %v, %v", back, err)
	}
}

func (h *accountHarness) state() string {
	if h.m.active {
		return string(Active)
	}
	return string(Suspended)
}

// onboard draws an account with a window at or inside the bounds and checks the VendorOnboarded event.
func onboard(t *rapid.T) accountModel {
	w := rapid.SampledFrom([]int{MinAckWindowMinutes, MinAckWindowMinutes + 1, 240, MaxAckWindowMinutes - 1, MaxAckWindowMinutes}).Draw(t, "window")
	return accountModel{window: w, active: true, ver: 1}
}

func runAccountModel(t *rapid.T, cov *modelCoverage) {
	m := onboard(t)
	a, evs, err := Onboard(NewAccount{ID: "V-1", Name: "Carrier A", AckWindowMinutes: m.window}, propNow.In(propZone))
	if err != nil {
		t.Fatalf("onboard(%d): %v", m.window, err)
	}
	want := []shared.Event{VendorOnboarded{Header: shared.Header{Version: 1, At: propNow}, VendorID: "V-1", Name: "Carrier A", AckWindowMinutes: m.window}}
	if !reflect.DeepEqual(evs, want) {
		t.Fatalf("onboard events %+v, want %+v", evs, want)
	}
	h := &accountHarness{a: a, m: m, clock: propNow, cov: cov}
	cov.repeat(t, map[string]func(*rapid.T){
		"suspend": h.suspend, "reinstate": h.reinstate, "ensureActive": h.ensureActive, "restore": h.restore,
	}, h.check, h.state)
}

// TestVendorAccountModelProp: Suspend, Reinstate, EnsureActive and Restore against an independent
// model. Every return value, error and event matches the model (a repeated command is a no-op
// without an event, A8; a refused reason changes nothing), every instant is UTC, and every reachable
// state round-trips through Snapshot/Restore.
func TestVendorAccountModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runAccountModel(t, nil) })
}

// TestVendorAccountModelPropCoverage: the generator reaches both states and every outcome.
func TestVendorAccountModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	rapid.Check(t, func(t *rapid.T) { runAccountModel(t, cov) })
	cov.require(t, []string{"ok:suspend", "noop:suspend", "refused:suspend", "ok:reinstate", "noop:reinstate"}, string(Active), string(Suspended))
}

// TestOnboardRefusesBadInputProp: Onboard refuses a window outside 60..1440 with
// ErrAckWindowOutOfRange, and an invalid id or name with a validation error, returning no account
// and no event.
func TestOnboardRefusesBadInputProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		in := NewAccount{ID: "V-1", Name: "Carrier A", AckWindowMinutes: 240}
		var want error
		switch rapid.IntRange(0, 4).Draw(t, "fault") {
		case 0:
			in.AckWindowMinutes, want = rapid.SampledFrom([]int{MinAckWindowMinutes - 1, MaxAckWindowMinutes + 1, 0, -60}).Draw(t, "window"), ErrAckWindowOutOfRange
		case 1:
			in.ID, want = ID(rapid.SampledFrom([]string{"", "-V", "V 1", strings.Repeat("v", shared.MaxID+1)}).Draw(t, "id")), shared.ErrValidation
		case 2:
			in.Name, want = rapid.SampledFrom([]string{"", " A", strings.Repeat("n", MaxName+1)}).Draw(t, "name"), shared.ErrValidation
		case 3:
			in.Name = strings.Repeat("n", MaxName)
		}
		a, evs, err := Onboard(in, propNow)
		if want == nil {
			if err != nil || a == nil || len(evs) != 1 {
				t.Fatalf("Onboard(%+v) = %v, %d events, %v", in, a, len(evs), err)
			}
			return
		}
		if !errors.Is(err, want) || a != nil || evs != nil {
			t.Fatalf("Onboard(%+v) = %v, %v, %v; want %v", in, a, evs, err, want)
		}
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
