package inbound_test

import (
	"strings"
	"testing"

	"github.com/claudioed/vendor-connectivity/internal/domain/inbound"
)

// The consumers warn with this text: it names the fault, never the value.
func TestParseGTINErrorNeverQuotesTheValue(t *testing.T) {
	if _, err := inbound.ParseGTIN("s3cret"); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error = %v, want one that does not quote the value", err)
	}
}
