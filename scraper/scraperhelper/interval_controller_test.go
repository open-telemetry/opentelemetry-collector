// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package scraperhelper

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.opentelemetry.io/collector/scraper"
)

// countingLogsScraper records how often it is scraped and emits one log record
// carrying its own name, so that a batch can be attributed to the scrapers that
// produced it.
type countingLogsScraper struct {
	name string
	mu   sync.Mutex
	n    int
}

func (c *countingLogsScraper) scrape(context.Context) (plog.Logs, error) {
	c.mu.Lock()
	c.n++
	c.mu.Unlock()

	logs := plog.NewLogs()
	lr := logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	lr.SetEventName(c.name)
	return logs, nil
}

func (c *countingLogsScraper) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

func newCountingScraperOption(t *testing.T, c *countingLogsScraper, interval time.Duration) ControllerOption {
	t.Helper()
	s, err := scraper.NewLogs(c.scrape)
	require.NoError(t, err)
	f := scraper.NewFactory(component.MustNewType("nop"), nil,
		scraper.WithLogs(func(context.Context, scraper.Settings, component.Config) (scraper.Logs, error) {
			return s, nil
		}, component.StabilityLevelAlpha))
	// 0 means "added the old way, with no interval of its own"; any other value,
	// negative included, goes through the new option.
	if interval == 0 {
		return AddFactoryWithConfig(f, nil)
	}
	return AddFactoryWithConfigAndInterval(f, nil, interval)
}

// batchRecorder captures the event names of each ConsumeLogs call, which is how
// a batch is attributed to the group that produced it.
type batchRecorder struct {
	mu      sync.Mutex
	batches [][]string
}

func (b *batchRecorder) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

func (b *batchRecorder) ConsumeLogs(_ context.Context, ld plog.Logs) error {
	var names []string
	for i := 0; i < ld.ResourceLogs().Len(); i++ {
		sls := ld.ResourceLogs().At(i).ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			lrs := sls.At(j).LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				names = append(names, lrs.At(k).EventName())
			}
		}
	}
	b.mu.Lock()
	b.batches = append(b.batches, names)
	b.mu.Unlock()
	return nil
}

func (b *batchRecorder) snapshot() [][]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([][]string, len(b.batches))
	copy(out, b.batches)
	return out
}

// A scraper given its own interval must be scraped on that interval rather than
// the controller's, so a scraper on a shorter interval runs more often.
func TestLogsControllerScrapesOnPerScraperInterval(t *testing.T) {
	fast := &countingLogsScraper{name: "fast"}
	slow := &countingLogsScraper{name: "slow"}

	cfg := NewDefaultControllerConfig()
	cfg.CollectionInterval = time.Hour // must not be what drives either scraper
	cfg.InitialDelay = 0

	r, err := NewLogsController(&cfg, receivertest.NewNopSettings(receivertest.NopType), consumertest.NewNop(),
		newCountingScraperOption(t, fast, 10*time.Millisecond),
		newCountingScraperOption(t, slow, 200*time.Millisecond),
	)
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, r.Shutdown(context.Background())) })

	require.Eventually(t, func() bool { return fast.count() >= 10 }, 10*time.Second, 5*time.Millisecond,
		"the scraper on the shorter interval should have been scraped repeatedly")

	// The controller interval is an hour, so neither scraper can be running on
	// it; the slow one must still be far behind the fast one.
	assert.Less(t, slow.count(), fast.count(),
		"the scraper on the longer interval must be scraped less often")
}

// Scrapers that resolve to the same interval must share a ticker, so that they
// are scraped together and emitted in a single ConsumeLogs call.
func TestLogsControllerGroupsEqualIntervalsIntoOneBatch(t *testing.T) {
	a := &countingLogsScraper{name: "a"}
	b := &countingLogsScraper{name: "b"}
	lone := &countingLogsScraper{name: "lone"}

	cfg := NewDefaultControllerConfig()
	cfg.CollectionInterval = time.Hour
	cfg.InitialDelay = 0

	rec := &batchRecorder{}
	r, err := NewLogsController(&cfg, receivertest.NewNopSettings(receivertest.NopType), rec,
		newCountingScraperOption(t, a, 10*time.Millisecond),
		newCountingScraperOption(t, b, 10*time.Millisecond),
		newCountingScraperOption(t, lone, 50*time.Millisecond),
	)
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, r.Shutdown(context.Background())) })

	require.Eventually(t, func() bool { return a.count() >= 5 && lone.count() >= 1 }, 10*time.Second, 5*time.Millisecond)

	var sawPair, sawLone bool
	for _, batch := range rec.snapshot() {
		switch len(batch) {
		case 2:
			// a and b share an interval, so they must arrive together.
			assert.ElementsMatch(t, []string{"a", "b"}, batch)
			sawPair = true
		case 1:
			// Only the scraper on its own interval may be emitted alone.
			assert.Equal(t, "lone", batch[0])
			sawLone = true
		default:
			t.Fatalf("unexpected batch of %d records: %v", len(batch), batch)
		}
	}
	assert.True(t, sawPair, "scrapers sharing an interval must be emitted in one batch")
	assert.True(t, sawLone, "a scraper on its own interval must be emitted separately")
}

// A non-positive interval means the controller's interval, so such a scraper
// must share a ticker with one that sets no interval at all, and the two must
// arrive in the same batch.
func TestLogsControllerNonPositiveIntervalUsesControllerInterval(t *testing.T) {
	unset := &countingLogsScraper{name: "unset"}
	negative := &countingLogsScraper{name: "negative"}

	cfg := NewDefaultControllerConfig()
	cfg.CollectionInterval = 10 * time.Millisecond
	cfg.InitialDelay = 0

	rec := &batchRecorder{}
	r, err := NewLogsController(&cfg, receivertest.NewNopSettings(receivertest.NopType), rec,
		newCountingScraperOption(t, unset, 0),
		newCountingScraperOption(t, negative, -1),
	)
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, r.Shutdown(context.Background())) })

	require.Eventually(t, func() bool { return unset.count() >= 3 }, 10*time.Second, 5*time.Millisecond)

	for _, batch := range rec.snapshot() {
		assert.ElementsMatch(t, []string{"unset", "negative"}, batch,
			"a non-positive interval must share the controller's ticker")
	}
}
