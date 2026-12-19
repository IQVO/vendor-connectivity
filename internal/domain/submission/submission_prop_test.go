package submission

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

var propT0 = time.Date(2026, 10, 22, 13, 0, 0, 0, time.UTC)

// subHarness is a Submission and its model: processing/processed, attempts and version.
type subHarness struct {
	s         *Submission
	notBefore time.Time
	done      bool
	status    Status
	attempts  int
	ver       int64
}

func (h *subHarness) recordAttempt(t *rapid.T) {
	n, err := h.s.RecordAttempt()
	switch {
	case h.done:
		if !errors.Is(err, ErrSubmissionAlreadyProcessed) || n != h.attempts {
			t.Fatalf("attempt on a processed submission: %d, %v", n, err)
		}
	default:
		if err != nil || n != h.attempts+1 {
			t.Fatalf("attempt %d: %d, %v", h.attempts+1, n, err)
		}
		h.attempts++
		h.ver++
	}
}

func (h *subHarness) complete(t *rapid.T) {
	at := rapid.SampledFrom([]time.Time{h.notBefore, h.notBefore.Add(-time.Nanosecond), h.notBefore.Add(time.Hour)}).Draw(t, "at")
	var o Outcome
	consistent := true
	switch rapid.IntRange(0, 3).Draw(t, "outcome") {
	case 0:
		o.Status = Success
	case 1:
		o.Status, o.Errors = Failure, []Error{{Code: "validation-failed", Message: "bad", Path: "lines[0]"}}
	case 2: // a failure that names no error
		o.Status, consistent = Failure, false
	default: // a success that carries an error
		o.Status, o.Errors, consistent = Success, []Error{{Code: "x", Message: "y"}}, false
	}
	evs, err := h.s.Complete(o, at)
	switch {
	case h.done:
		if !errors.Is(err, ErrSubmissionAlreadyProcessed) {
			t.Fatalf("second outcome: %v", err)
		}
	case at.Before(h.notBefore):
		if !errors.Is(err, ErrSubmissionNotDue) {
			t.Fatalf("before notBefore: %v", err)
		}
	case !consistent:
		if !errors.Is(err, shared.ErrValidation) {
			t.Fatalf("inconsistent outcome %+v: %v", o, err)
		}
	default:
		if err != nil || len(evs) != 1 {
			t.Fatalf("complete: %v, %d events", err, len(evs))
		}
		h.done, h.status = true, o.Status
		h.ver++
	}
}

func (h *subHarness) check(t *rapid.T) {
	s := h.s
	wantStatus := Processing
	if h.done {
		wantStatus = h.status
	}
	if s.Status() != wantStatus || s.Attempts() != h.attempts || s.Version() != h.ver {
		t.Fatalf("submission %s attempts=%d v%d; model %s attempts=%d v%d", s.Status(), s.Attempts(), s.Version(), wantStatus, h.attempts, h.ver)
	}
	if s.Due(h.notBefore.Add(-time.Nanosecond)) || !s.Due(h.notBefore) {
		t.Fatal("Due must flip exactly at notBefore")
	}
	snap := s.Snapshot()
	back, err := Restore(snap)
	if err != nil || !reflect.DeepEqual(back.Snapshot(), snap) {
		t.Fatalf("Restore(Snapshot()) = %+v, %v; want %+v", back, err, snap)
	}
}

// TestSubmissionLifecycleProp: the outcome is set once and never before notBefore; failed passes
// are counted until then; every reachable state round-trips through Snapshot/Restore.
func TestSubmissionLifecycleProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		delay := time.Duration(rapid.IntRange(0, 120).Draw(t, "delaySec")) * time.Second
		s, err := Receive(NewSubmission{ID: "tx-1", VendorID: "V-1", Kind: KindAcknowledgement, Payload: []byte(`{"a":1}`), PONumber: "PO-1"}, propT0, delay)
		if err != nil {
			t.Fatalf("receive: %v", err)
		}
		h := &subHarness{s: s, notBefore: propT0.Add(delay), ver: 1}
		t.Repeat(map[string]func(*rapid.T){"attempt": h.recordAttempt, "complete": h.complete, "": h.check})
	})
}

// TestReceiveRejectsBadInputProp: a payload must be valid JSON, a negative delay is refused.
func TestReceiveRejectsBadInputProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		payload := rapid.SliceOf(rapid.Byte()).Draw(t, "payload")
		delay := time.Duration(rapid.IntRange(-3, 3).Draw(t, "delay")) * time.Second
		s, err := Receive(NewSubmission{ID: "tx-1", VendorID: "V-1", Kind: KindInventory, Payload: payload}, propT0, delay)
		jsonOK := len(payload) > 0 && validJSON(payload)
		if (err == nil) != (jsonOK && delay >= 0) {
			t.Fatalf("payload %q delay %v: err = %v", payload, delay, err)
		}
		if err == nil && !s.NotBefore().Equal(propT0.Add(delay)) {
			t.Fatalf("notBefore = %v, want receivedAt+%v", s.NotBefore(), delay)
		}
	})
}

func validJSON(b []byte) bool { return json.Valid(b) }
