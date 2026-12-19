package network

import (
	"errors"
	"reflect"
	"testing"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
)

// TestNodeRegistrationPositionDoesNotMatterProp: node-topology's facts may reach the view before
// NodeRegistered (a stub is created and filled later, ADR 0003). Wherever the registration lands in
// the stream, and with the profile declarations in any order and redelivered, the row is the same:
// the registration's identity, the highest profile revision with its handling time, and the status of
// the status events in their own order (RETIRED final), or PROPOSED when none arrived.
func TestNodeRegistrationPositionDoesNotMatterProp(t *testing.T) {
	type decl struct{ Rev, Handling int }
	rapid.Check(t, func(t *rapid.T) {
		reg := Registered{NodeID: "n-1", NodeType: TypeReturnsCenter, Subtype: "S", Operator: rapid.SampledFrom([]Operator{OperatorVendor, OperatorNetwork}).Draw(t, "op"),
			VendorID: "V-1", VendorNodeCode: "SITE-1", RegionID: "r-1", Timezone: "UTC"}
		revs := rapid.SliceOfNDistinct(rapid.IntRange(1, 9), 0, 4, func(r int) int { return r }).Draw(t, "revisions")
		statuses := rapid.SliceOfN(rapid.SampledFrom([]Status{StatusActive, StatusSuspended, StatusRetired}), 0, 4).Draw(t, "statuses")
		want := Node{ID: "n-1", Operator: reg.Operator, VendorID: "V-1", VendorNodeCode: "SITE-1", NodeType: TypeReturnsCenter, Subtype: "S",
			RegionID: "r-1", Timezone: "UTC", Status: StatusProposed}
		var stream []func(Node) (Node, error)
		for _, r := range revs {
			d := decl{r, r * 10}
			if r > want.ProfileRevision {
				want.ProfileRevision, want.HandlingTimeMinutes = d.Rev, d.Handling
			}
			stream = append(stream, func(n Node) (Node, error) { return n.OnProfileDeclared("n-1", d.Rev, d.Handling) })
		}
		stream = rapid.Permutation(stream).Draw(t, "profileOrder")
		want.Status = foldStatuses(statuses)
		for _, s := range statuses {
			stream = append(stream, func(n Node) (Node, error) { return n.OnStatus("n-1", s) })
		}
		at := rapid.IntRange(0, len(stream)).Draw(t, "registrationAt")
		stream = append(stream[:at], append([]func(Node) (Node, error){func(n Node) (Node, error) { return n.OnRegistered(reg) }}, stream[at:]...)...)
		if rapid.Bool().Draw(t, "redeliverProfile") && len(revs) > 0 {
			r := rapid.SampledFrom(revs).Draw(t, "again")
			stream = append(stream, func(n Node) (Node, error) { return n.OnProfileDeclared("n-1", r, r*10) })
		}
		n := replayNode(t, stream)
		if !reflect.DeepEqual(n, want) {
			t.Fatalf("registration at %d of %d:\n got %+v\nwant %+v", at, len(stream), n, want)
		}
	})
}

// foldStatuses is the status the view must show after the status events in order: PROPOSED when
// none arrived, else the last one, except that RETIRED is final.
func foldStatuses(statuses []Status) Status {
	st := StatusProposed
	for _, s := range statuses {
		if st != StatusRetired {
			st = s
		}
	}
	return st
}

// replayNode applies the events in order to the zero row.
func replayNode(t *rapid.T, stream []func(Node) (Node, error)) Node {
	n := Node{}
	for i, apply := range stream {
		next, err := apply(n)
		if err != nil {
			t.Fatalf("event %d: %v", i, err)
		}
		n = next
	}
	return n
}

// TestNodeRefusesInvalidFactsProp: an event with an invalid node id, operator, profile or status is
// refused with a validation error and the zero row (the stored row is kept by the caller).
func TestNodeRefusesInvalidFactsProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		stored := Node{ID: "n-1", Operator: OperatorVendor, VendorID: "V-1", Status: StatusActive, ProfileRevision: 2, HandlingTimeMinutes: 30}
		badID := rapid.SampledFrom([]string{"", "-n", "n 1"}).Draw(t, "badId")
		var got Node
		var err error
		switch rapid.IntRange(0, 6).Draw(t, "fault") {
		case 0:
			got, err = stored.OnRegistered(Registered{NodeID: badID, Operator: OperatorNetwork})
		case 1:
			got, err = stored.OnRegistered(Registered{NodeID: "n-1", Operator: rapid.SampledFrom([]Operator{OperatorUnknown, "PARTNER"}).Draw(t, "op")})
		case 2:
			reg := Registered{NodeID: "n-1", Operator: OperatorVendor, VendorID: "V-1", VendorNodeCode: "c"}
			if rapid.Bool().Draw(t, "noVendor") {
				reg.VendorID = ""
			} else {
				reg.VendorNodeCode = ""
			}
			got, err = stored.OnRegistered(reg)
		case 3:
			got, err = stored.OnProfileDeclared(badID, 3, 10)
		case 4:
			rev, handling := 3, -1
			if rapid.Bool().Draw(t, "badRev") {
				rev, handling = rapid.SampledFrom([]int{0, -1}).Draw(t, "rev"), 0
			}
			got, err = stored.OnProfileDeclared("n-1", rev, handling)
		case 5:
			got, err = stored.OnStatus(badID, StatusSuspended)
		default:
			got, err = stored.OnStatus("n-1", rapid.SampledFrom([]Status{StatusProposed, "", "GONE"}).Draw(t, "status"))
		}
		if !errors.Is(err, shared.ErrValidation) || !reflect.DeepEqual(got, Node{}) {
			t.Fatalf("invalid fact: %+v, %v; want the zero row and a validation error", got, err)
		}
	})
}
