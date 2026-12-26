package errdesc_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/claudioed/vendor-connectivity/internal/application/errdesc"
	"github.com/claudioed/vendor-connectivity/internal/application/gateway"
)

func TestSafeDropsTheUpstreamMessage(t *testing.T) {
	err := errors.Join(errors.New("upstream refused"), &gateway.RefusalError{Status: 409, Code: "ErrX", Message: "secret-value"})
	got := errdesc.Safe(err)
	if strings.Contains(got, "secret-value") || !strings.Contains(got, "409 ErrX") {
		t.Fatalf("got %q", got)
	}
}
