//go:build integration

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	kafkago "github.com/segmentio/kafka-go"

	inboundkafka "github.com/claudioed/vendor-connectivity/internal/adapters/inbound/kafka"
	"github.com/claudioed/vendor-connectivity/internal/application/ports"
	"github.com/claudioed/vendor-connectivity/internal/application/usecases"
	"github.com/claudioed/vendor-connectivity/internal/domain/shared"
	"github.com/claudioed/vendor-connectivity/internal/testing/pgtest"
)

// PartnerApplicationApproved (ADR 0020) against the real Postgres adapters of
// the composition root and, for the wiring, the real entry point on real Kafka.

func approvedEvent(t *testing.T, id, partnerID string) []byte {
	t.Helper()
	return inputEvent(t, id, "/retailnetwork/partner-onboarding", inboundkafka.TypePartnerApplicationApproved, "app-1",
		`{"applicationId":"app-1","partnerId":"`+partnerID+`","legalName":"Northwind Study Vendor","lanes":["VENDOR"],"ackWindowMinutes":120,"approvedAt":"2026-12-27T12:00:00Z"}`)
}

// appendThenFail writes the real outbox rows and then fails, so the rollback
// has all three writes (inbox claim, account, outbox row) to undo.
type appendThenFail struct{ ports.EventOutbox }

var errAfterAppend = errors.New("failure after the outbox append")

func (a appendThenFail) Append(ctx context.Context, evs ...shared.Event) error {
	if err := a.EventOutbox.Append(ctx, evs...); err != nil {
		return err
	}
	return errAfterAppend
}

func TestPartnerApprovalCommitsInboxAccountAndOutboxTogether(t *testing.T) {
	pool := pgtest.NewPool(t)
	rows := func() [3]int {
		return [3]int{pgtest.Count(t, pool, "processed_events"), pgtest.Count(t, pool, "vendor_accounts"), pgtest.Count(t, pool, "outbox_events")}
	}
	consumer := func(deps usecases.Deps) *inboundkafka.Consumer {
		svc := usecases.New(deps, usecases.Config{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		return &inboundkafka.Consumer{Name: "partner", Topic: "partner", Handlers: inboundkafka.PartnerOnboardingHandlers(svc)}
	}
	ctx := context.Background()
	good := postgresAdapters(pool).deps
	broken := good
	broken.Outbox = appendThenFail{good.Outbox}
	msg := approvedEvent(t, "pa-1", "vendor-north")

	if err := consumer(broken).HandleMessage(ctx, msg); !errors.Is(err, errAfterAppend) {
		t.Fatalf("handle = %v, want the injected failure", err)
	}
	if got := rows(); got != [3]int{0, 0, 0} {
		t.Fatalf("after the failure (inbox, accounts, outbox) = %v, want nothing", got)
	}
	for range 2 { // the retry applies it, the redelivery is skipped
		if err := consumer(good).HandleMessage(ctx, msg); err != nil {
			t.Fatal(err)
		}
	}
	if got := rows(); got != [3]int{1, 1, 1} {
		t.Fatalf("after the retry (inbox, accounts, outbox) = %v, want one of each", got)
	}
	if err := consumer(good).HandleMessage(ctx, approvedEvent(t, "pa-2", "vendor-north")); err != nil {
		t.Fatal(err)
	}
	if got := rows(); got != [3]int{2, 1, 1} {
		t.Fatalf("approval of an existing account (inbox, accounts, outbox) = %v", got)
	}
}

// The real entry point consumes the topic under APPLICATION_CONSUMER_GROUP,
// serves while the topic does not exist yet and onboards once it appears.
func TestRunOnboardsAVendorFromAnApprovedApplication(t *testing.T) {
	_, dbURL := startPostgres(t)
	_, brokers := startKafka(t)
	stub := newNeighbourStub(t)
	s := env{dbURL: dbURL, brokers: brokers, addr: freeAddr(t), neighbours: stub.srv.URL}.start(t)
	t.Cleanup(s.stopQuietly)

	const topic = inboundkafka.PartnerOnboarding
	createTopic(t, brokers, topic)
	produce(t, brokers, topic, kafkago.Message{Key: []byte("app-1"), Value: approvedEvent(t, "pa-run", "vendor-run")})

	waitFor(t, 90*time.Second, "the approved vendor's account", func() bool {
		status, body := s.try(http.MethodGet, "/vendors/vendor-run", "", "")
		return status == http.StatusOK && strings.Contains(body, `"ackWindowMinutes":120`)
	})
}
