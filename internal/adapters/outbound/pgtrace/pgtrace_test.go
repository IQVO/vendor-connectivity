package pgtrace

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestRedactKeepsClassAndDropsText(t *testing.T) {
	pg := fmt.Errorf("q: %w", &pgconn.PgError{Severity: "ERROR", Code: "22P02", Message: `bad "s3cret"`})
	var got *pgconn.PgError
	if !errors.As(redact(pg), &got) || got.Code != "22P02" || strings.Contains(got.Error(), "s3cret") {
		t.Errorf("postgres: %v", redact(pg))
	}
	if !errors.Is(redact(pgx.ErrNoRows), pgx.ErrNoRows) || redact(nil) != nil {
		t.Error("no rows and nil must pass through")
	}
	if err := redact(fmt.Errorf("s3cret: %w", context.Canceled)); !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "s3cret") {
		t.Error("cancellation must stay recognisable")
	}
	if err := redact(errors.New("s3cret")); strings.Contains(err.Error(), "s3cret") {
		t.Errorf("other: %v", err)
	}
}
