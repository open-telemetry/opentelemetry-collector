// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package scraperhelper

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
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
	return AddFactory(f, nil, WithCollectionInterval(interval))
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

// Every test below runs inside a synctest bubble, so the intervals are fake time
// and the scrape counts are exact rather than "at least". The controller scrapes
// once when a group starts and then once per interval, so a group on interval i
// has been scraped 1+t/i times at bubble time t.
//
// receiver.Settings is built outside the bubble on purpose:
// receivertest.NewNopSettings uses crypto/rand, which panics inside a bubble in
// FIPS mode on Go 1.26 (golang/go#78557). Shutdown is called inside the bubble,
// because a bubble must have no goroutines left when its function returns, which
// rules out the usual t.Cleanup.

// A scraper given its own interval must be scraped on that interval rather than
// the controller's, so a scraper on a shorter interval runs more often.
func TestLogsControllerScrapesOnPerScraperInterval(t *testing.T) {
	set := receivertest.NewNopSettings(receivertest.NopType)
	synctest.Test(t, func(t *testing.T) {
		fast := &countingLogsScraper{name: "fast"}
		slow := &countingLogsScraper{name: "slow"}

		cfg := NewDefaultControllerConfig()
		cfg.CollectionInterval = time.Hour // must not be what drives either scraper
		cfg.InitialDelay = 0

		r, err := NewLogsController(&cfg, set, consumertest.NewNop(),
			newCountingScraperOption(t, fast, time.Second),
			newCountingScraperOption(t, slow, 20*time.Second),
		)
		require.NoError(t, err)
		require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))

		time.Sleep(10 * time.Second)
		synctest.Wait()

		// Neither scraper can be on the controller's hourly interval: the fast one
		// has ticked at 0s..10s, and the slow one has not reached its first tick.
		assert.Equal(t, 11, fast.count(), "the 1s scraper must be scraped once per second")
		assert.Equal(t, 1, slow.count(), "the 20s scraper must only have its start-up scrape")

		require.NoError(t, r.Shutdown(context.Background()))
	})
}

// Scrapers that resolve to the same interval must share a ticker, so that they
// are scraped together and emitted in a single ConsumeLogs call.
func TestLogsControllerGroupsEqualIntervalsIntoOneBatch(t *testing.T) {
	set := receivertest.NewNopSettings(receivertest.NopType)
	synctest.Test(t, func(t *testing.T) {
		a := &countingLogsScraper{name: "a"}
		b := &countingLogsScraper{name: "b"}
		lone := &countingLogsScraper{name: "lone"}

		cfg := NewDefaultControllerConfig()
		cfg.CollectionInterval = time.Hour
		cfg.InitialDelay = 0

		rec := &batchRecorder{}
		r, err := NewLogsController(&cfg, set, rec,
			newCountingScraperOption(t, a, time.Second),
			newCountingScraperOption(t, b, time.Second),
			newCountingScraperOption(t, lone, 5*time.Second),
		)
		require.NoError(t, err)
		require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))

		time.Sleep(10 * time.Second)
		synctest.Wait()

		var pairs, lones int
		for i, batch := range rec.snapshot() {
			switch len(batch) {
			case 2:
				// a and b share an interval, so they must arrive together.
				assert.ElementsMatch(t, []string{"a", "b"}, batch, "batch %d", i)
				pairs++
			case 1:
				// Only the scraper on its own interval may be emitted alone.
				assert.Equal(t, "lone", batch[0], "batch %d", i)
				lones++
			default:
				t.Fatalf("batch %d has %d records: %v", i, len(batch), batch)
			}
		}
		// a and b tick at 0s..10s; lone at 0s, 5s and 10s.
		assert.Equal(t, 11, pairs, "scrapers sharing an interval must be emitted in one batch")
		assert.Equal(t, 3, lones, "a scraper on its own interval must be emitted separately")

		require.NoError(t, r.Shutdown(context.Background()))
	})
}

// A non-positive interval means the controller's interval, so such a scraper
// must share a ticker with one that sets no interval at all, and the two must
// arrive in the same batch.
func TestLogsControllerNonPositiveIntervalUsesControllerInterval(t *testing.T) {
	set := receivertest.NewNopSettings(receivertest.NopType)
	synctest.Test(t, func(t *testing.T) {
		unset := &countingLogsScraper{name: "unset"}
		negative := &countingLogsScraper{name: "negative"}

		cfg := NewDefaultControllerConfig()
		cfg.CollectionInterval = time.Second
		cfg.InitialDelay = 0

		rec := &batchRecorder{}
		r, err := NewLogsController(&cfg, set, rec,
			newCountingScraperOption(t, unset, 0),
			newCountingScraperOption(t, negative, -1),
		)
		require.NoError(t, err)
		require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))

		time.Sleep(5 * time.Second)
		synctest.Wait()

		batches := rec.snapshot()
		// One batch per tick at 0s..5s, not one batch per scraper.
		assert.Len(t, batches, 6, "a non-positive interval must not get a ticker of its own")
		for i, batch := range batches {
			assert.ElementsMatch(t, []string{"unset", "negative"}, batch,
				"batch %d: a non-positive interval must share the controller's ticker", i)
		}

		require.NoError(t, r.Shutdown(context.Background()))
	})
}

// Setting no interval and setting the controller's interval outright mean the
// same thing, so the two scrapers must share a ticker and arrive in one batch.
// Grouping on the configured value rather than the resolved one used to put them
// in separate groups, which split a single batch in two.
func TestLogsControllerGroupsExplicitIntervalWithControllerInterval(t *testing.T) {
	set := receivertest.NewNopSettings(receivertest.NopType)
	synctest.Test(t, func(t *testing.T) {
		unset := &countingLogsScraper{name: "unset"}
		explicit := &countingLogsScraper{name: "explicit"}

		cfg := NewDefaultControllerConfig()
		cfg.CollectionInterval = time.Second
		cfg.InitialDelay = 0

		rec := &batchRecorder{}
		r, err := NewLogsController(&cfg, set, rec,
			newCountingScraperOption(t, unset, 0),
			newCountingScraperOption(t, explicit, time.Second),
		)
		require.NoError(t, err)
		require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))

		time.Sleep(5 * time.Second)
		synctest.Wait()

		batches := rec.snapshot()
		// Six ticks, one batch each. Grouping on the configured value produced
		// twelve batches of one record here, which is the regression.
		assert.Len(t, batches, 6, "the two scrapers must share one ticker, not have one each")
		for i, batch := range batches {
			assert.ElementsMatch(t, []string{"unset", "explicit"}, batch,
				"batch %d: scrapers resolving to the same interval must share a ticker", i)
		}

		require.NoError(t, r.Shutdown(context.Background()))
	})
}

// AddFactory with no options must behave exactly like AddFactoryWithConfig: the
// scraper is scraped on the controller's interval and shares its ticker.
func TestAddFactoryWithoutOptionsUsesControllerInterval(t *testing.T) {
	set := receivertest.NewNopSettings(receivertest.NopType)
	synctest.Test(t, func(t *testing.T) {
		withOption := &countingLogsScraper{name: "with-option"}
		withoutOption := &countingLogsScraper{name: "without-option"}

		cfg := NewDefaultControllerConfig()
		cfg.CollectionInterval = time.Second
		cfg.InitialDelay = 0

		optionless, err := scraper.NewLogs(withoutOption.scrape)
		require.NoError(t, err)
		optionlessFactory := scraper.NewFactory(component.MustNewType("nop"), nil,
			scraper.WithLogs(func(context.Context, scraper.Settings, component.Config) (scraper.Logs, error) {
				return optionless, nil
			}, component.StabilityLevelAlpha))

		rec := &batchRecorder{}
		r, err := NewLogsController(&cfg, set, rec,
			AddFactory(optionlessFactory, nil),
			newCountingScraperOption(t, withOption, time.Second),
		)
		require.NoError(t, err)
		require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))

		time.Sleep(3 * time.Second)
		synctest.Wait()

		batches := rec.snapshot()
		assert.Len(t, batches, 4, "an optionless scraper must share the controller's ticker")
		for i, batch := range batches {
			assert.ElementsMatch(t, []string{"with-option", "without-option"}, batch, "batch %d", i)
		}

		require.NoError(t, r.Shutdown(context.Background()))
	})
}

// TestLogsControllerWithNoScrapersStillTicks pins the behaviour of a controller
// that was given no scrapers at all, which a receiver produces when none of its
// collections are enabled. Grouping must not turn that into a controller with no
// scrape loop, because it emitted an (empty) batch per interval before.
func TestLogsControllerWithNoScrapersStillTicks(t *testing.T) {
	set := receivertest.NewNopSettings(receivertest.NopType)
	synctest.Test(t, func(t *testing.T) {
		cfg := NewDefaultControllerConfig()
		cfg.CollectionInterval = time.Second
		cfg.InitialDelay = 0

		rec := &batchRecorder{}
		r, err := NewLogsController(&cfg, set, rec)
		require.NoError(t, err)
		require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))

		time.Sleep(5 * time.Second)
		synctest.Wait()

		assert.Len(t, rec.snapshot(), 6,
			"a controller with no scrapers should still scrape on its interval")

		require.NoError(t, r.Shutdown(context.Background()))
	})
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
	return AddFactory(f, nil, WithCollectionInterval(interval))
}

// The metrics controller groups by interval through the same path as the logs
// controller, so a metrics scraper given its own interval must also be scraped
// on it rather than on the controller's.
func TestMetricsControllerScrapesOnPerScraperInterval(t *testing.T) {
	set := receivertest.NewNopSettings(receivertest.NopType)
	synctest.Test(t, func(t *testing.T) {
		fast := &countingMetricsScraper{}
		slow := &countingMetricsScraper{}

		cfg := NewDefaultControllerConfig()
		cfg.CollectionInterval = time.Hour
		cfg.InitialDelay = 0

		r, err := NewMetricsController(&cfg, set, consumertest.NewNop(),
			newCountingMetricsOption(t, fast, time.Second),
			newCountingMetricsOption(t, slow, 30*time.Second),
		)
		require.NoError(t, err)
		require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))

		time.Sleep(10 * time.Second)
		synctest.Wait()

		// The slow scraper shares the controller but not the ticker, so it is
		// still on its start-up scrape while the fast one has ticked ten times.
		assert.Equal(t, 11, fast.count(), "the 1s scraper must run despite the 1h controller interval")
		assert.Equal(t, 1, slow.count())

		require.NoError(t, r.Shutdown(context.Background()))
	})
}
