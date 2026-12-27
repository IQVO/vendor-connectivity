//go:build integration

package outbox_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	outboundkafka "github.com/claudioed/vendor-connectivity/internal/adapters/outbound/kafka"
	relay "github.com/claudioed/vendor-connectivity/internal/adapters/outbound/outbox"
	"github.com/claudioed/vendor-connectivity/internal/adapters/outbound/postgres"
	"github.com/claudioed/vendor-connectivity/internal/application/outbox"
	"github.com/claudioed/vendor-connectivity/internal/testing/kafkatest"
	"github.com/claudioed/vendor-connectivity/internal/testing/pgtest"
)

// The relay sends one message per WriteMessages call (that is what keeps the
// stop-at-first-failure order), so the production writer must not linger on a
// batch that will never fill: with kafka-go's 1s default BatchTimeout the
// backlog drains at one event per second.
func TestRelayDrainsABacklogThroughTheProductionSink(t *testing.T) {
	const rows = 50
	ctx := context.Background()
	brokers := kafkatest.Brokers(t)
	pool := pgtest.NewPool(t)
	topic := kafkatest.Topic(t, "relay-throughput")
	repo := postgres.NewOutboxRepo(pool)
	msgs := make([]outbox.Message, rows)
	for i := range msgs {
		id := fmt.Sprintf("evt-%d", i)
		msgs[i] = outbox.Message{
			EventID: id, Topic: topic, EventType: "relay.throughput", Subject: id,
			Key: []byte(id), DataSchema: "urn:test", Value: []byte(`{}`),
		}
	}
	if err := repo.Insert(ctx, msgs...); err != nil {
		t.Fatal(err)
	}
	sink := outboundkafka.NewRelaySink(brokers)
	t.Cleanup(func() { _ = sink.Close() })
	r := relay.NewRelay(repo, sink, nil)

	start := time.Now()
	n, err := r.RelayOnce(ctx)
	took := time.Since(start)

	if err != nil || n != rows {
		t.Fatalf("published %d of %d: %v", n, rows, err)
	}
	t.Logf("published %d rows in %s (%.1f events/s)", n, took, float64(n)/took.Seconds())
	if took > 10*time.Second {
		t.Fatalf("draining %d rows took %s, want under 10s", rows, took)
	}
	kafkatest.ReadN(t, topic, rows, 30*time.Second)
}
