package decodeerr_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/claudioed/vendor-connectivity/internal/adapters/decodeerr"
)

func TestDescribeNeverQuotesTheInput(t *testing.T) {
	var n struct{ N int8 }
	var at struct{ At time.Time }
	_, stamp := time.Parse(time.RFC3339, "secret-value")
	for _, err := range []error{
		json.Unmarshal([]byte(`{"N":987654321}`), &n),
		json.Unmarshal([]byte(`{"At":"secret-value"}`), &at),
		json.Unmarshal([]byte(`{"N":secret-value}`), &n),
		stamp,
		errors.New(`found bytes "secret-value"`),
	} {
		if err == nil {
			t.Fatal("expected a decode error")
		}
		got := decodeerr.Describe(err)
		if got == "" || strings.Contains(got, "secret-value") || strings.Contains(got, "987654321") {
			t.Errorf("Describe(%v) = %q", err, got)
		}
	}
}
