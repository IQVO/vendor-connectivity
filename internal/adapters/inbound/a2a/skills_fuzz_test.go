package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"

	"github.com/claudioed/vendor-connectivity/internal/application/ports"
	"github.com/claudioed/vendor-connectivity/internal/application/views"
	"github.com/claudioed/vendor-connectivity/internal/domain/network"
	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

// fzSecret stands for infrastructure detail (a DSN) that must never reach an agent client.
const fzSecret = "postgres://user:s3cret@db:5432/vendor"

// fzReads is a Reads that records its calls and answers with the error picked by sel.
type fzReads struct {
	sel   uint8
	calls []string
}

func (r *fzReads) answer() error {
	switch r.sel % 7 {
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
		return errors.New("dial " + fzSecret)
	}
	return nil
}

func (r *fzReads) GetPurchaseOrder(_ context.Context, vendorID, poNumber string) (views.PurchaseOrder, error) {
	r.calls = append(r.calls, vendorID+"|"+poNumber)
	return views.PurchaseOrder{PONumber: poNumber, VendorID: vendorID, State: "ISSUED"}, r.answer()
}

func (r *fzReads) GetScorecard(_ context.Context, vendorID, nodeID string) (views.Scorecard, error) {
	r.calls = append(r.calls, vendorID+"|"+nodeID)
	return views.Scorecard{}, r.answer()
}

// FuzzParseSkillRequest: the first message part of any shape never panics the parser; it either yields a
// request with a skill name decoded from exactly one JSON document, or a 400 malformed-skill-request problem.
func FuzzParseSkillRequest(f *testing.F) {
	for _, s := range []string{``, `{}`, `{"skill":"get_purchase_order","arguments":{"vendorId":"V-1","poNumber":"PO-1"}}`, `{"skill":"x"}{}`, `{"skill":"x"}}`, `{"skill":1}`,
		`{"skill":"x","extra":1}`, `[1]`, `null`, `{"skill":"x","arguments":`, "\x00"} {
		f.Add(s, false)
	}
	f.Add(`{"skill":"get_node_scorecard"}`, true)
	f.Fuzz(func(t *testing.T, raw string, asData bool) {
		part := a2a.NewTextPart(raw)
		if asData {
			var v any
			if json.Unmarshal([]byte(raw), &v) != nil {
				t.Skip()
			}
			part = a2a.NewDataPart(v)
		}
		req, prob := parseSkillRequest(&a2asrv.ExecutorContext{Message: a2a.NewMessage(a2a.MessageRoleUser, part)})
		if prob != nil {
			if prob.Type != "malformed-skill-request" || prob.Status != 400 {
				t.Fatalf("problem %+v for %q", prob, raw)
			}
			return
		}
		if req.Skill == "" || !json.Valid([]byte(raw)) && !asData {
			t.Fatalf("accepted %q as skill %q", raw, req.Skill)
		}
	})
}

// FuzzSkillRun: any skill name and argument bytes reach exactly one outcome (a result or a problem, never both
// or neither, never a panic); the neighbour is called only with non-blank ids without NUL, exactly as given; a
// NUL id is a 404 and a bad argument document a 400, both before any call; no problem leaks infrastructure detail.
func FuzzSkillRun(f *testing.F) {
	f.Add(true, `{"vendorId":"V-1","poNumber":"PO-1"}`, uint8(0))
	f.Add(false, `{"vendorId":"V-1","nodeId":"n-1"}`, uint8(6))
	f.Add(true, `{"vendorId":"V-1","poNumber":"PO\u0000-1"}`, uint8(0))
	f.Add(false, `{"vendorId":" ","nodeId":"n-1"}`, uint8(0))
	f.Add(true, `{"vendorId":"V-1","poNumber":"PO-1","x":1}`, uint8(1))
	f.Add(false, `{"vendorId":"V-1","nodeId":"n-1"}}`, uint8(2))
	f.Add(true, ``, uint8(3))
	f.Fuzz(func(t *testing.T, order bool, args string, sel uint8) {
		skill := skillGetNodeScorecard
		if order {
			skill = skillGetPurchaseOrder
		}
		reads := &fzReads{sel: sel}
		dto, prob := run(context.Background(), Deps{Reads: reads}, skillRequest{Skill: skill, Arguments: json.RawMessage(args)})
		if hasResult := dto.PurchaseOrder != nil || dto.Scorecard != nil; hasResult == (prob != nil) {
			t.Fatalf("outcome is neither a result nor a problem: dto=%+v prob=%+v", dto, prob)
		}
		if prob != nil && (strings.Contains(prob.Detail, fzSecret) || strings.Contains(prob.summary(), "s3cret")) {
			t.Fatalf("problem leaks infrastructure detail: %+v", prob)
		}
		fzCheckCalls(t, order, args, reads, prob)
	})
}

// fzArgs decodes the arguments with the oracle's own copy of the rule: the same struct (encoding/json
// matches keys case-insensitively) and decodeStrict's documented absent-document case.
func fzArgs(order bool, args string) (vendorID, id string, decodable bool) {
	if order {
		var a purchaseOrderArgs
		if decodeStrict([]byte(args), &a) == nil {
			return a.VendorID, a.PONumber, true
		}
		return "", "", false
	}
	var a scorecardArgs
	if decodeStrict([]byte(args), &a) == nil {
		return a.VendorID, a.NodeID, true
	}
	return "", "", false
}

// fzCheckCalls: the neighbour is called at most once, only for decodable arguments with non-blank ids and no
// NUL; a NUL id is a 404.
func fzCheckCalls(t *testing.T, order bool, args string, reads *fzReads, prob *problem) {
	t.Helper()
	vendorID, id, decodable := fzArgs(order, args)
	blank := strings.TrimSpace(vendorID) == "" || strings.TrimSpace(id) == ""
	nul := strings.ContainsRune(id, 0)
	switch {
	case len(reads.calls) > 1:
		t.Fatalf("one skill call reached the neighbour %d times", len(reads.calls))
	case len(reads.calls) == 1 && (blank || nul || !decodable):
		t.Fatalf("neighbour called for blank/NUL/undecodable arguments %q: %v", args, reads.calls)
	case len(reads.calls) == 0 && prob == nil:
		t.Fatalf("a result without a call for %q", args)
	case nul && !blank && decodable && (prob == nil || prob.Status != 404):
		t.Fatalf("a NUL id must be a 404, got %+v", prob)
	}
}

// FuzzUnknownSkill: a skill name this agent does not offer is always a 400 unknown-skill, never a call.
func FuzzUnknownSkill(f *testing.F) {
	f.Add("delete_purchase_order", `{}`)
	f.Add("", `{}`)
	f.Add("GET_PURCHASE_ORDER", `{"vendorId":"V-1","poNumber":"PO-1"}`)
	f.Fuzz(func(t *testing.T, skill, args string) {
		if skill == skillGetPurchaseOrder || skill == skillGetNodeScorecard {
			t.Skip()
		}
		reads := &fzReads{}
		_, prob := run(context.Background(), Deps{Reads: reads}, skillRequest{Skill: skill, Arguments: json.RawMessage(args)})
		if prob == nil || prob.Type != "unknown-skill" || prob.Status != 400 || len(reads.calls) != 0 {
			t.Fatalf("skill %q: problem %+v, calls %v", skill, prob, reads.calls)
		}
	})
}
