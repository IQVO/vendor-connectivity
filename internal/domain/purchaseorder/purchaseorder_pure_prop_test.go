package purchaseorder

import (
	"testing"
	"time"

	"pgregory.net/rapid"
)

// TestComputeAckByProp: ackBy is the earlier of issuedAt+window and requiredShipBy-handling, in UTC.
func TestComputeAckByProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		issued := time.Unix(rapid.Int64Range(0, 4_000_000_000).Draw(t, "issued"), 0)
		window := time.Duration(rapid.Int64Range(1, 24*60).Draw(t, "windowMin")) * time.Minute
		shipBy := issued.Add(time.Duration(rapid.Int64Range(-600, 6000).Draw(t, "shipByMin")) * time.Minute)
		handling := time.Duration(rapid.Int64Range(0, 600).Draw(t, "handlingMin")) * time.Minute
		got := ComputeAckBy(issued, window, shipBy, handling)
		byWindow, byShip := issued.Add(window), shipBy.Add(-handling)
		if got.After(byWindow) || got.After(byShip) {
			t.Fatalf("ackBy %v is later than a bound (%v, %v)", got, byWindow, byShip)
		}
		if !got.Equal(byWindow) && !got.Equal(byShip) {
			t.Fatalf("ackBy %v is neither bound (%v, %v)", got, byWindow, byShip)
		}
		if got.Location() != time.UTC {
			t.Fatalf("ackBy is not UTC: %v", got.Location())
		}
	})
}

// TestNumberForProp: the poNumber is deterministic in (assignmentId, releaseNo) and separates releases.
func TestNumberForProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a := rapid.StringMatching(`[a-z0-9-]{1,12}`).Draw(t, "assignment")
		r := rapid.IntRange(1, MaxReleaseNo-1).Draw(t, "release")
		n := NumberFor(a, r)
		if n != NumberFor(a, r) || len(n) != len("PO-")+16 {
			t.Fatalf("NumberFor(%q, %d) = %q is not stable or not PO-<16 hex>", a, r, n)
		}
		if n == NumberFor(a, r+1) {
			t.Fatalf("releases %d and %d of %q share poNumber %q", r, r+1, a, n)
		}
	})
}
