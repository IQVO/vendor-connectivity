package inbound

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"testing"
	"time"

	"pgregory.net/rapid"
)

var packT0 = time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)

// TestPackLevelReplayOrderProp: one CatalogItemPackagingDeclared and any number of
// CatalogItemPackLevelRetired for the same GTIN, in any order and redelivered, always give the same
// row: the declaration's facts, the latest retirement instant (in UTC), and active exactly when no
// retirement is at or after the declaration (a retirement that predates it is stale).
func TestPackLevelReplayOrderProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		gtin := "00012345678905"
		d := Declared{CatalogItemID: "c-1", Level: LevelCase, GTIN: gtin, ChildGTIN: "", UnitsPerPack: 12, DeclaredAt: packT0.In(time.FixedZone("X", 3600))}
		offsets := rapid.SliceOfN(rapid.SampledFrom([]time.Duration{-time.Hour, -time.Nanosecond, 0, time.Nanosecond, time.Hour}), 0, 4).Draw(t, "retirements")
		evs := []packEvent{{declare: true}}
		wantActive, wantRetired := true, time.Time{}
		for _, o := range offsets {
			r := packT0.Add(o)
			evs = append(evs, packEvent{at: r})
			if !r.Before(packT0) {
				wantActive = false
			}
			if r.After(wantRetired) {
				wantRetired = r
			}
		}
		for _, i := range rapid.SliceOfN(rapid.IntRange(0, len(evs)-1), 0, 3).Draw(t, "redeliveries") {
			evs = append(evs, evs[i])
		}
		evs = rapid.Permutation(evs).Draw(t, "order")
		row := replayPack(t, d, evs)
		want := PackLevel{CatalogItemID: "c-1", Level: LevelCase, GTIN: gtin, UnitsPerPack: 12, Active: wantActive, DeclaredAt: packT0, RetiredAt: wantRetired}
		if !reflect.DeepEqual(row, want) {
			t.Fatalf("after %+v:\n got %+v\nwant %+v", evs, row, want)
		}
	})
}

// packEvent is one event of the replay: the declaration, or a retirement at an instant.
type packEvent struct {
	declare bool
	at      time.Time
}

// replayPack applies the events in order to an empty row, each retirement in a non-UTC zone.
func replayPack(t *rapid.T, d Declared, evs []packEvent) PackLevel {
	row := PackLevel{}
	for _, e := range evs {
		var err error
		if e.declare {
			row, err = row.OnDeclared(d)
		} else {
			row, err = row.OnRetired(Retired{CatalogItemID: d.CatalogItemID, Level: d.Level, GTIN: d.GTIN, RetiredAt: e.at.In(time.FixedZone("Y", -7200))})
		}
		if err != nil {
			t.Fatalf("event %+v: %v", e, err)
		}
	}
	return row
}

// TestActiveLevelsReferenceProp: ActiveLevels equals a naive reference: keep the active rows, then a
// stable sort by the documented level order (EACH, INNER, CASE, PALLET) and the GTIN.
func TestActiveLevelsReferenceProp(t *testing.T) {
	rank := map[Level]int{LevelEach: 1, LevelInner: 2, LevelCase: 3, LevelPallet: 4}
	rapid.Check(t, func(t *rapid.T) {
		rows := rapid.SliceOfN(rapid.Custom(func(t *rapid.T) PackLevel {
			return PackLevel{CatalogItemID: "c-1", Level: rapid.SampledFrom([]Level{LevelEach, LevelInner, LevelCase, LevelPallet}).Draw(t, "level"),
				GTIN: fmt.Sprintf("G%d", rapid.IntRange(1, 4).Draw(t, "gtin")), UnitsPerPack: rapid.IntRange(1, 3).Draw(t, "units"), Active: rapid.Bool().Draw(t, "active")}
		}), 0, 8).Draw(t, "rows")
		in := slices.Clone(rows)
		want := []PackLevel{}
		for _, r := range rows {
			if r.Active {
				want = append(want, r)
			}
		}
		sort.SliceStable(want, func(i, j int) bool {
			if rank[want[i].Level] != rank[want[j].Level] {
				return rank[want[i].Level] < rank[want[j].Level]
			}
			return want[i].GTIN < want[j].GTIN
		})
		got := ActiveLevels(rows)
		if !sameLevelKeys(got, want) || !reflect.DeepEqual(rows, in) {
			t.Fatalf("ActiveLevels(%+v) = %+v, want %+v (input unchanged)", in, got, want)
		}
	})
}

// sameLevelKeys compares two results by level, GTIN and active flag: rows that tie on both sort
// keys may come in either order (ActiveLevels does not promise a stable sort).
func sameLevelKeys(a, b []PackLevel) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Level != b[i].Level || a[i].GTIN != b[i].GTIN || !a[i].Active {
			return false
		}
	}
	return true
}
