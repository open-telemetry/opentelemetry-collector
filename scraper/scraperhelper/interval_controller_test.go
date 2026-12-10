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
	"go.opentelemetry.io/collector/pdata/pmetric"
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

// Setting no interval and setting the controller's interval outright mean the
// same thing, so the two scrapers must share a ticker and arrive in one batch.
// Grouping on the configured value rather than the resolved one used to put them
// in separate groups, which split a single batch in two.
func TestLogsControllerGroupsExplicitIntervalWithControllerInterval(t *testing.T) {
	unset := &countingLogsScraper{name: "unset"}
	explicit := &countingLogsScraper{name: "explicit"}

	cfg := NewDefaultControllerConfig()
	cfg.CollectionInterval = 10 * time.Millisecond
	cfg.InitialDelay = 0

	rec := &batchRecorder{}
	r, err := NewLogsController(&cfg, receivertest.NewNopSettings(receivertest.NopType), rec,
		newCountingScraperOption(t, unset, 0),
		newCountingScraperOption(t, explicit, 10*time.Millisecond),
	)
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, r.Shutdown(context.Background())) })

	require.Eventually(t, func() bool { return unset.count() >= 3 && explicit.count() >= 3 },
		10*time.Second, 5*time.Millisecond)

	for i, batch := range rec.snapshot() {
		assert.ElementsMatch(t, []string{"unset", "explicit"}, batch,
			"batch %d: scrapers resolving to the same interval must share a ticker", i)
	}
}

// TestLogsControllerWithNoScrapersStillTicks pins the behaviour of a controller
// that was given no scrapers at all, which a receiver produces when none of its
// collections are enabled. Grouping must not turn that into a controller with no
// scrape loop, because it emitted an (empty) batch per interval before.
func TestLogsControllerWithNoScrapersStillTicks(t *testing.T) {
	cfg := NewDefaultControllerConfig()
	cfg.CollectionInterval = 20 * time.Millisecond
	cfg.InitialDelay = 0

	rec := &batchRecorder{}
	r, err := NewLogsController(&cfg, receivertest.NewNopSettings(receivertest.NopType), rec)
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	defer func() { require.NoError(t, r.Shutdown(context.Background())) }()

	require.Eventually(t, func() bool {
		return len(rec.snapshot()) >= 3
	}, time.Second, 10*time.Millisecond, "a controller with no scrapers should still scrape on its interval")
}

// countingMetricsScraper records how often it is scraped.
type countingMetricsScraper struct {
	mu sync.Mutex
	n  int
}

func (c *countingMetricsScraper) scrape(context.Context) (pmetric.Metrics, error) {
	c.mu.Lock()
	c.n++
	c.mu.Unlock()
	return pmetric.NewMetrics(), nil
}

func (c *countingMetricsScraper) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

func newCountingMetricsOption(t *testing.T, c *countingMetricsScraper, interval time.Duration) ControllerOption {
	t.Helper()
	s, err := scraper.NewMetrics(c.scrape)
	require.NoError(t, err)
	f := scraper.NewFactory(component.MustNewType("nop"), nil,
		scraper.WithMetrics(func(context.Context, scraper.Settings, component.Config) (scraper.Metrics, error) {
			return s, nil
		}, component.StabilityLevelAlpha))
	return AddFactoryWithConfigAndInterval(f, nil, interval)
}

// The metrics controller groups by interval through the same path as the logs
// controller, so a metrics scraper given its own interval must also be scraped
// on it rather than on the controller's.
func TestMetricsControllerScrapesOnPerScraperInterval(t *testing.T) {
	fast := &countingMetricsScraper{}
	slow := &countingMetricsScraper{}

	cfg := NewDefaultControllerConfig()
	cfg.CollectionInterval = time.Hour
	cfg.InitialDelay = 0

	r, err := NewMetricsController(&cfg, receivertest.NewNopSettings(receivertest.NopType), consumertest.NewNop(),
		newCountingMetricsOption(t, fast, 10*time.Millisecond),
		newCountingMetricsOption(t, slow, 500*time.Millisecond),
	)
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	defer func() { require.NoError(t, r.Shutdown(context.Background())) }()

	require.Eventually(t, func() bool {
		return fast.count() >= 10
	}, time.Second, 5*time.Millisecond, "the 10ms scraper should run repeatedly despite the 1h controller interval")

	// The slow scraper shares the controller but not the ticker, so it must lag
	// far behind rather than keep pace with the fast one.
	assert.Less(t, slow.count(), fast.count())
}
