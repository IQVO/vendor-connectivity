package network

import (
	"testing"

	"pgregory.net/rapid"
)

func drawStatus(t *rapid.T) Status {
	return rapid.SampledFrom([]Status{StatusActive, StatusSuspended, StatusRetired}).Draw(t, "status")
}

// TestNodeStatusEventsProp: RETIRED is final whatever arrives later, any other status follows the
// last event, and a redelivered event changes nothing.
func TestNodeStatusEventsProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := Node{}
		retired := false
		want := Status("")
		for _, s := range rapid.SliceOfN(rapid.Custom(drawStatus), 1, 12).Draw(t, "events") {
			next, err := n.OnStatus("n-1", s)
			if err != nil {
				t.Fatalf("OnStatus(%s): %v", s, err)
			}
			again, _ := next.OnStatus("n-1", s)
			if again != next {
				t.Fatalf("a redelivered %s changed the node: %+v -> %+v", s, next, again)
			}
			if !retired {
				want = s
			}
			retired = retired || s == StatusRetired
			n = next
			if n.Status != want {
				t.Fatalf("status %s after %s, want %s", n.Status, s, want)
			}
		}
	})
}

// TestNodeProfileRevisionNeverGoesBackProp: a profile with a revision that is not higher than the
// stored one is ignored, so ProfileRevision never decreases and the handling time is the one of the
// highest revision seen (first one wins on a tie).
func TestNodeProfileRevisionNeverGoesBackProp(t *testing.T) {
	type decl struct{ Rev, Handling int }
	rapid.Check(t, func(t *rapid.T) {
		n := Node{}
		best := decl{}
		for _, d := range rapid.SliceOfN(rapid.Custom(func(t *rapid.T) decl {
			return decl{rapid.IntRange(1, 6).Draw(t, "rev"), rapid.IntRange(0, 500).Draw(t, "handling")}
		}), 1, 12).Draw(t, "declarations") {
			next, err := n.OnProfileDeclared("n-1", d.Rev, d.Handling)
			if err != nil {
				t.Fatalf("OnProfileDeclared(%+v): %v", d, err)
			}
			if next.ProfileRevision < n.ProfileRevision {
				t.Fatalf("revision went back: %d -> %d", n.ProfileRevision, next.ProfileRevision)
			}
			if d.Rev > best.Rev {
				best = d
			}
			n = next
			if n.ProfileRevision != best.Rev || n.HandlingTimeMinutes != best.Handling {
				t.Fatalf("node holds rev %d / %d min, want %+v", n.ProfileRevision, n.HandlingTimeMinutes, best)
			}
		}
	})
}

// TestEnsureOwnedByProp: a node is visible to exactly the vendor that operates it.
func TestEnsureOwnedByProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		owner := rapid.SampledFrom([]string{"V-1", "V-2"}).Draw(t, "owner")
		asker := rapid.SampledFrom([]string{"V-1", "V-2", ""}).Draw(t, "asker")
		op := rapid.SampledFrom([]Operator{OperatorVendor, OperatorNetwork, OperatorUnknown}).Draw(t, "operator")
		err := Node{Operator: op, VendorID: owner}.EnsureOwnedBy(asker)
		if (err == nil) != (op == OperatorVendor && asker == owner) {
			t.Fatalf("operator %q owner %q asker %q: err = %v", op, owner, asker, err)
		}
	})
}
