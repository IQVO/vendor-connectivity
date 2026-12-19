package submission

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

var (
	propT0   = time.Date(2026, 10, 22, 13, 0, 0, 0, time.UTC)
	propZone = time.FixedZone("BRT", -3*60*60)
)

// subModel is the oracle of a Submission, written from the package doc (ADR 0002, ADR 0016): the
// outcome is set once and never before notBefore, every pass without an outcome is one attempt (at
// most MaxAttempts), a retryable refusal is kept until the next one or the outcome, every change is
// one version step.
type subModel struct {
	kind        Kind
	notBefore   time.Time
	status      Status
	attempts    int
	ver         int64
	processedAt time.Time
	errs        []Error
	refusal     Error
	resultNode  string
}

type subHarness struct {
	s     *Submission
	m     subModel
	clock time.Time
	cov   *modelCoverage
}

// want is the snapshot the model predicts.
func (h *subHarness) want() Snapshot {
	po := ""
	if h.m.kind == KindAcknowledgement {
		po = "PO-1"
	}
	return Snapshot{ID: "tx-1", VendorID: "V-1", Kind: h.m.kind, Status: h.m.status, Payload: []byte(`{"a":1}`), PONumber: po,
		ResultNodeID: h.m.resultNode, ReceivedAt: propT0, NotBefore: h.m.notBefore, ProcessedAt: h.m.processedAt,
		Errors: append([]Error(nil), h.m.errs...), LastRefusal: h.m.refusal, Attempts: h.m.attempts, Version: h.m.ver}
}

func (h *subHarness) done() bool { return h.m.status != Processing }

// passRefusal is the refusal a pass may record, unless the submission is processed or capped.
func (h *subHarness) passRefusal() (string, error) {
	switch {
	case h.done():
		return "processed", ErrSubmissionAlreadyProcessed
	case h.m.attempts >= MaxAttempts:
		return "cap", shared.ErrValidation
	}
	return "", nil
}

func (h *subHarness) recordAttempt(t *rapid.T) {
	n, err := h.s.RecordAttempt()
	label, want := h.passRefusal()
	if want != nil {
		h.cov.ran("refused:attempt:" + label)
		if !errors.Is(err, want) || n != h.m.attempts {
			t.Fatalf("attempt (%s): %d, %v; want %d, %v", label, n, err, h.m.attempts, want)
		}
		return
	}
	h.cov.ran("ok:attempt")
	h.m.attempts++
	h.m.ver++
	if err != nil || n != h.m.attempts {
		t.Fatalf("attempt: %d, %v; want %d", n, err, h.m.attempts)
	}
}

// refusalText pairs a neighbour text with what the submission must keep for a field of limit
// characters whose fallback is fb. The cases are literal, not computed by the code under test.
func refusalText(t *rapid.T, name string, limit int, fb string) (in, want string) {
	switch rapid.IntRange(0, 6).Draw(t, name) {
	case 0:
		return "", fb
	case 1:
		return " \x01\t ", fb // only spaces and control characters
	case 2:
		return " a\tb\n", "a b" // inner control becomes a space, ends trimmed
	case 3:
		return strings.Repeat("é", limit+3), strings.Repeat("é", limit) // clipped in characters, not bytes
	case 4:
		return strings.Repeat("x", limit-1) + " y", strings.Repeat("x", limit-1) // clipped then trimmed
	case 5:
		return "\xffok", "ok" // invalid UTF-8 becomes a space, then trimmed
	default:
		return "ErrStockLocked", "ErrStockLocked"
	}
}

func (h *subHarness) recordRefusal(t *rapid.T) {
	code, wantCode := refusalText(t, "code", MaxCode, "ErrRefused")
	msg, wantMsg := refusalText(t, "message", MaxMessage, "the neighbour refused the request")
	path, wantPath := refusalText(t, "path", MaxPath, "")
	n, err := h.s.RecordRefusal(Error{Code: code, Message: msg, Path: path})
	label, want := h.passRefusal()
	if want != nil {
		h.cov.ran("refused:refusal:" + label)
		if !errors.Is(err, want) || n != h.m.attempts {
			t.Fatalf("refusal (%s): %d, %v; want %d, %v", label, n, err, h.m.attempts, want)
		}
		return
	}
	h.cov.ran("ok:refusal")
	h.m.attempts++
	h.m.ver++
	h.m.refusal = Error{Code: wantCode, Message: wantMsg, Path: wantPath}
	if err != nil || n != h.m.attempts {
		t.Fatalf("refusal: %d, %v; want %d", n, err, h.m.attempts)
	}
}

// drawOutcome draws an outcome and whether the domain must accept it.
func (h *subHarness) drawOutcome(t *rapid.T) (Outcome, string) {
	bad := Error{Code: "validation-failed", Message: "bad", Path: "lines[0]"}
	switch rapid.IntRange(0, 9).Draw(t, "outcome") {
	case 0, 1:
		return Outcome{Status: Success}, ""
	case 2, 3:
		return Outcome{Status: Failure, Errors: []Error{bad}}, ""
	case 4:
		errs := make([]Error, MaxErrors)
		for i := range errs {
			errs[i] = bad
		}
		return Outcome{Status: Failure, Errors: errs}, ""
	case 5: // the node a NODE_REGISTRATION created
		o := Outcome{Status: Success, NodeID: "n-9"}
		if h.m.kind != KindNodeRegistration {
			return o, "node"
		}
		return o, ""
	case 6:
		return Outcome{Status: Failure, Errors: make([]Error, MaxErrors+1)}, "errors"
	case 7:
		return Outcome{Status: Failure, Errors: []Error{{Code: " x", Message: "m"}}}, "errors"
	case 8:
		return Outcome{Status: rapid.SampledFrom([]Status{Failure, Processing, "DONE"}).Draw(t, "status")}, "status"
	default:
		return Outcome{Status: Success, Errors: []Error{bad}}, "status"
	}
}

func (h *subHarness) complete(t *rapid.T) {
	at := rapid.SampledFrom([]time.Time{h.m.notBefore, h.m.notBefore.Add(-time.Nanosecond), h.m.notBefore.Add(time.Hour), h.m.notBefore.Add(2 * time.Hour)}).Draw(t, "at")
	if rapid.Bool().Draw(t, "zoned") {
		at = at.In(propZone)
	}
	o, invalid := h.drawOutcome(t)
	evs, err := h.s.Complete(o, at)
	var want error
	switch {
	case h.done():
		h.cov.ran("refused:complete:processed")
		want = ErrSubmissionAlreadyProcessed
	case at.Before(h.m.notBefore):
		h.cov.ran("refused:complete:notdue")
		want = ErrSubmissionNotDue
	case invalid != "":
		h.cov.ran("refused:complete:" + invalid)
		want = shared.ErrValidation
	}
	if want != nil {
		if !errors.Is(err, want) || evs != nil {
			t.Fatalf("complete(%+v at %v) = %v, %v; want %v", o, at, evs, err, want)
		}
		return
	}
	h.cov.ran("ok:complete:" + string(o.Status))
	h.m.status, h.m.processedAt, h.m.errs, h.m.resultNode, h.m.refusal = o.Status, at.UTC(), append([]Error(nil), o.Errors...), o.NodeID, Error{}
	h.m.ver++
	wantEvs := []shared.Event{SubmissionProcessed{Header: shared.Header{Version: h.m.ver, At: at.UTC()}, TransactionID: "tx-1", VendorID: "V-1",
		Kind: h.m.kind, Status: o.Status, ErrorCount: len(o.Errors)}}
	if err != nil || !reflect.DeepEqual(evs, wantEvs) {
		t.Fatalf("complete(%+v): %+v, %v; want %+v", o, evs, err, wantEvs)
	}
	if len(o.Errors) > 0 {
		o.Errors[0].Code = "MUTATED" // the caller's slice is not aliased
	}
}

// due is the observe command: Due flips exactly at notBefore, whatever the state.
func (h *subHarness) due(t *rapid.T) {
	if h.s.Due(h.m.notBefore.Add(-time.Nanosecond)) || !h.s.Due(h.m.notBefore) || !h.s.Due(h.m.notBefore.Add(time.Hour)) {
		t.Fatal("Due must flip exactly at notBefore")
	}
}

// restore reloads the submission from its snapshot with every instant re-zoned. In half the draws
// of a PROCESSING submission it loads the persisted row of the same submission at MaxAttempts-1 or
// MaxAttempts passes, so the cap is reachable.
func (h *subHarness) restore(t *rapid.T) {
	s := h.s.Snapshot()
	s.ReceivedAt, s.NotBefore = s.ReceivedAt.In(propZone), s.NotBefore.In(propZone)
	if !s.ProcessedAt.IsZero() {
		s.ProcessedAt = s.ProcessedAt.In(propZone)
	}
	if !h.done() && rapid.Bool().Draw(t, "nearCap") {
		s.Attempts = rapid.SampledFrom([]int{MaxAttempts - 1, MaxAttempts}).Draw(t, "attempts")
		h.m.attempts = s.Attempts
	}
	back, err := Restore(s)
	if err != nil {
		t.Fatalf("a reachable state does not Restore: %v (%+v)", err, s)
	}
	h.s = back
}

func (h *subHarness) check(t *rapid.T) {
	s, want := h.s, h.want()
	if got := s.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("submission %+v\nmodel      %+v", got, want)
	}
	ref, pending := s.LastRefusal()
	got := Snapshot{ID: s.ID(), VendorID: s.VendorID(), Kind: s.Kind(), Status: s.Status(), Payload: s.Payload(), PONumber: s.PONumber(),
		NodeID: s.NodeID(), ResultNodeID: s.ResultNodeID(), ReceivedAt: s.ReceivedAt(), NotBefore: s.NotBefore(), ProcessedAt: s.ProcessedAt(),
		Errors: s.Errors(), LastRefusal: ref, Attempts: s.Attempts(), Version: s.Version()}
	if !reflect.DeepEqual(got, want) || pending != (want.LastRefusal != Error{}) {
		t.Fatalf("getters %+v (pending %v)\nmodel   %+v", got, pending, want)
	}
	if _, err := Restore(s.Snapshot()); err != nil {
		t.Fatalf("Restore(Snapshot()): %v", err)
	}
}

func (h *subHarness) state() string {
	if !h.done() && h.m.refusal != (Error{}) {
		return "PROCESSING_REFUSED"
	}
	return string(h.m.status)
}

func runSubmissionModel(t *rapid.T, cov *modelCoverage) {
	kind := rapid.SampledFrom([]Kind{KindAcknowledgement, KindNodeRegistration}).Draw(t, "kind")
	delay := time.Duration(rapid.SampledFrom([]int{0, 1, 90}).Draw(t, "delaySec")) * time.Second
	in := NewSubmission{ID: "tx-1", VendorID: "V-1", Kind: kind, Payload: []byte(`{"a":1}`)}
	if kind == KindAcknowledgement {
		in.PONumber = "PO-1"
	}
	s, err := Receive(in, propT0.In(propZone), delay)
	if err != nil {
		t.Fatalf("receive: %v", err)
	}
	h := &subHarness{s: s, m: subModel{kind: kind, notBefore: propT0.Add(delay), status: Processing, ver: 1}, clock: propT0, cov: cov}
	cov.repeat(t, map[string]func(*rapid.T){
		"attempt": h.recordAttempt, "refusal": h.recordRefusal, "complete": h.complete, "due": h.due, "restore": h.restore,
	}, h.check, h.state)
}

// TestSubmissionModelProp: RecordAttempt, RecordRefusal, Complete, Due and Restore against an
// independent model. Every return value, error and event matches the model; a refused command
// changes nothing; the refusal text is cleaned and clipped to the SubmissionError bounds; the cap
// holds at MaxAttempts; every reachable state round-trips through Snapshot/Restore in UTC.
func TestSubmissionModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runSubmissionModel(t, nil) })
}

// TestSubmissionModelPropCoverage: the generator reaches every state and every outcome (both refusal
// kinds of both pass commands, every refusal of Complete, both terminal states). Three rapid.Check
// runs are pooled: the cap outcomes need a near-cap Restore before the outcome ends the submission.
func TestSubmissionModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	for range 3 {
		rapid.Check(t, func(t *rapid.T) { runSubmissionModel(t, cov) })
	}
	cov.require(t, []string{
		"ok:attempt", "refused:attempt:processed", "refused:attempt:cap",
		"ok:refusal", "refused:refusal:processed", "refused:refusal:cap",
		"ok:complete:SUCCESS", "ok:complete:FAILURE", "refused:complete:processed", "refused:complete:notdue",
		"refused:complete:node", "refused:complete:errors", "refused:complete:status",
	}, string(Processing), "PROCESSING_REFUSED", string(Success), string(Failure))
}

// TestReceiveRejectsBadInputProp: a payload must be valid JSON, a negative delay is refused.
func TestReceiveRejectsBadInputProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		payload := rapid.SliceOf(rapid.Byte()).Draw(t, "payload")
		delay := time.Duration(rapid.IntRange(-3, 3).Draw(t, "delay")) * time.Second
		s, err := Receive(NewSubmission{ID: "tx-1", VendorID: "V-1", Kind: KindInventory, Payload: payload}, propT0, delay)
		jsonOK := len(payload) > 0 && json.Valid(payload)
		if (err == nil) != (jsonOK && delay >= 0) {
			t.Fatalf("payload %q delay %v: err = %v", payload, delay, err)
		}
		if err == nil && !s.NotBefore().Equal(propT0.Add(delay)) {
			t.Fatalf("notBefore = %v, want receivedAt+%v", s.NotBefore(), delay)
		}
	})
}
