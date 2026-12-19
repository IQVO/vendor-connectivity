package usecases

import (
	"errors"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/vendor-connectivity/internal/application/ports"
)

// FuzzDecodeTokens: any string a client sends as nextToken never panics a decoder; a token it accepts names
// a position (non-empty key, non-zero instant) and survives an encode/decode round trip; a refusal is always
// ErrInvalidCursor.
func FuzzDecodeTokens(f *testing.F) {
	f.Add(encodeToken(pageToken{IssuedAt: time.Date(2026, 10, 22, 13, 0, 0, 0, time.UTC), PONumber: "PO-1", VendorID: "V-1"}))
	f.Add(encodeShipmentToken(shipmentToken{ShippedAt: time.Date(2026, 10, 22, 13, 0, 0, 0, time.UTC), ShipmentID: "SHP-1", VendorID: "V-1", NodeID: "n-1"}))
	f.Add(encodeAdviceToken(adviceToken{ReadyAt: time.Date(2026, 10, 22, 13, 0, 0, 0, time.UTC), AuthorizationID: "RA-1", VendorID: "V-1"}))
	for _, s := range []string{"", "!", "e30", "bnVsbA", "eyJ0IjoibmVnIn0", "e30=="} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		fzOrderToken(t, s)
		fzShipmentToken(t, s)
		fzAdviceToken(t, s)
	})
}

func fzOrderToken(t *testing.T, s string) {
	t.Helper()
	tok, err := decodeToken(s)
	switch {
	case err != nil:
		if !errors.Is(err, ports.ErrInvalidCursor) {
			t.Fatalf("decodeToken(%q) refused with %v", s, err)
		}
	case tok.PONumber == "" || tok.IssuedAt.IsZero():
		t.Fatalf("decodeToken(%q) accepted an empty position %+v", s, tok)
	default:
		back, err := decodeToken(encodeToken(tok))
		if err != nil || back.PONumber != tok.PONumber || !back.IssuedAt.Equal(tok.IssuedAt) || back.VendorID != tok.VendorID || back.NodeID != tok.NodeID {
			t.Fatalf("token %+v does not round-trip: %+v, %v", tok, back, err)
		}
	}
}

func fzShipmentToken(t *testing.T, s string) {
	t.Helper()
	tok, err := decodeShipmentToken(s)
	switch {
	case err != nil:
		if !errors.Is(err, ports.ErrInvalidCursor) {
			t.Fatalf("decodeShipmentToken(%q) refused with %v", s, err)
		}
	case tok.ShipmentID == "" || tok.ShippedAt.IsZero():
		t.Fatalf("decodeShipmentToken(%q) accepted an empty position %+v", s, tok)
	}
}

func fzAdviceToken(t *testing.T, s string) {
	t.Helper()
	tok, err := decodeAdviceToken(s)
	switch {
	case err != nil:
		if !errors.Is(err, ports.ErrInvalidCursor) {
			t.Fatalf("decodeAdviceToken(%q) refused with %v", s, err)
		}
	case tok.AuthorizationID == "" || tok.ReadyAt.IsZero():
		t.Fatalf("decodeAdviceToken(%q) accepted an empty position %+v", s, tok)
	}
}

// TestTokenRoundTripProp: every position a poll can issue decodes back to itself.
func TestTokenRoundTripProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		at := time.Unix(rapid.Int64Range(1, 4_000_000_000).Draw(t, "sec"), int64(rapid.IntRange(0, 999_999_999).Draw(t, "nsec"))).UTC()
		id := rapid.StringMatching(`[A-Za-z0-9][A-Za-z0-9._:-]{0,30}`).Draw(t, "id")
		vendor := rapid.StringMatching(`V-[0-9]{1,3}`).Draw(t, "vendor")
		node := rapid.SampledFrom([]string{"", "n-1"}).Draw(t, "node")
		got, err := decodeToken(encodeToken(pageToken{IssuedAt: at, PONumber: id, VendorID: vendor, NodeID: node}))
		if err != nil || !got.IssuedAt.Equal(at) || got.PONumber != id || got.VendorID != vendor || got.NodeID != node {
			t.Fatalf("order token round trip: %+v, %v", got, err)
		}
		sh, err := decodeShipmentToken(encodeShipmentToken(shipmentToken{ShippedAt: at, ShipmentID: id, VendorID: vendor, NodeID: node}))
		if err != nil || !sh.ShippedAt.Equal(at) || sh.ShipmentID != id || sh.VendorID != vendor || sh.NodeID != node {
			t.Fatalf("shipment token round trip: %+v, %v", sh, err)
		}
	})
}
