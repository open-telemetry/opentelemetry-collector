// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package controller // import "go.opentelemetry.io/collector/scraper/scraperhelper/internal/controller"

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/receiver/receivertest"
)

// mockScraper implements component.Component for testing.
type mockScraper struct {
	component.StartFunc
	component.ShutdownFunc
}

func nopScrapeFunc(context.Context, *Controller[component.Component], []component.Component) error {
	return nil
}

func newTestController(
	t *testing.T,
	cfg *ControllerConfig,
	scrapeFunc func(context.Context, *Controller[component.Component], []component.Component) error,
	scrapers ...component.Component,
) *Controller[component.Component] {
	t.Helper()
	return newTestControllerWithSettings(t, receivertest.NewNopSettings(receivertest.NopType), cfg, scrapeFunc, scrapers...)
}

// newTestControllerWithSettings lets synctest tests create the settings outside the bubble.
// receivertest.NewNopSettings uses crypto/rand, which panics inside a synctest bubble in
// FIPS mode on Go 1.26 (golang/go#78557).
func newTestControllerWithSettings(
	t *testing.T,
	set receiver.Settings,
	cfg *ControllerConfig,
	scrapeFunc func(context.Context, *Controller[component.Component], []component.Component) error,
	scrapers ...component.Component,
) *Controller[component.Component] {
	t.Helper()
	ctrl, err := NewController(cfg, set, scrapers, scrapeFunc, nil)
	require.NoError(t, err)
	return ctrl
}

func TestNewController(t *testing.T) {
	t.Parallel()

	scrapeFunc := func(context.Context, *Controller[component.Component], []component.Component) error { return nil }

	for _, tc := range []struct {
		name     string
		cfg      *ControllerConfig
		scrapers []component.Component
		tickerCh <-chan time.Time
	}{
		{
			name: "default config",
			cfg: func() *ControllerConfig {
				cfg := NewDefaultControllerConfig()
				return &cfg
			}(),
		},
		{
			name: "custom collection interval and timeout",
			cfg: &ControllerConfig{
				CollectionInterval: 5 * time.Second,
				InitialDelay:       2 * time.Second,
				Timeout:            10 * time.Second,
			},
		},
		{
			name: "with ticker channel",
			cfg: func() *ControllerConfig {
				cfg := NewDefaultControllerConfig()
				return &cfg
			}(),
			tickerCh: make(<-chan time.Time),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			scrapers := tc.scrapers
			if scrapers == nil {
				scrapers = []component.Component{}
			}

			ctrl, err := NewController(
				tc.cfg,
				receivertest.NewNopSettings(receivertest.NopType),
				scrapers,
				scrapeFunc,
				tc.tickerCh,
			)

			require.NoError(t, err)
			require.NotNil(t, ctrl)

			assert.Equal(t, tc.cfg.CollectionInterval, ctrl.collectionInterval)
			assert.Equal(t, tc.cfg.InitialDelay, ctrl.initialDelay)
			assert.Equal(t, tc.cfg.Timeout, ctrl.Timeout)
			assert.Equal(t, scrapers, ctrl.Scrapers)
			assert.NotNil(t, ctrl.Obsrecv)
			assert.NotNil(t, ctrl.done)
		})
	}
}

func TestStartScrapersStarted(t *testing.T) {
	t.Parallel()

	var started int
	startFunc := component.StartFunc(func(context.Context, component.Host) error {
		started++
		return nil
	})

	cfg := &ControllerConfig{CollectionInterval: time.Minute}
	ctrl := newTestController(t, cfg, nopScrapeFunc,
		&mockScraper{StartFunc: startFunc},
		&mockScraper{StartFunc: startFunc},
	)

	require.NoError(t, ctrl.Start(context.Background(), componenttest.NewNopHost()))
	assert.Equal(t, 2, started)
	require.NoError(t, ctrl.Shutdown(context.Background()))
}

func TestStartScraperError(t *testing.T) {
	t.Parallel()

	errScraper := errors.New("scraper start failed")
	cfg := &ControllerConfig{CollectionInterval: time.Minute}
	ctrl := newTestController(t, cfg, nopScrapeFunc,
		&mockScraper{StartFunc: component.StartFunc(func(context.Context, component.Host) error {
			return errScraper
		})},
	)

	err := ctrl.Start(context.Background(), componenttest.NewNopHost())
	require.ErrorIs(t, err, errScraper)
}

func TestShutdownScrapers(t *testing.T) {
	t.Parallel()

	var shutdownOrder []int
	cfg := &ControllerConfig{CollectionInterval: time.Minute}
	ctrl := newTestController(t, cfg, nopScrapeFunc,
		&mockScraper{ShutdownFunc: component.ShutdownFunc(func(context.Context) error {
			shutdownOrder = append(shutdownOrder, 1)
			return nil
		})},
		&mockScraper{ShutdownFunc: component.ShutdownFunc(func(context.Context) error {
			shutdownOrder = append(shutdownOrder, 2)
			return nil
		})},
	)

	require.NoError(t, ctrl.Start(context.Background(), componenttest.NewNopHost()))
	require.NoError(t, ctrl.Shutdown(context.Background()))

	assert.Equal(t, []int{1, 2}, shutdownOrder)
}

func TestShutdownScraperErrors(t *testing.T) {
	t.Parallel()

	errShutdown1 := errors.New("shutdown error 1")
	errShutdown2 := errors.New("shutdown error 2")
	cfg := &ControllerConfig{CollectionInterval: time.Minute}
	ctrl := newTestController(t, cfg, nopScrapeFunc,
		&mockScraper{ShutdownFunc: component.ShutdownFunc(func(context.Context) error {
			return errShutdown1
		})},
		&mockScraper{ShutdownFunc: component.ShutdownFunc(func(context.Context) error {
			return errShutdown2
		})},
	)

	require.NoError(t, ctrl.Start(context.Background(), componenttest.NewNopHost()))
	err := ctrl.Shutdown(context.Background())
	require.Error(t, err)
	require.ErrorIs(t, err, errShutdown1)
	require.ErrorIs(t, err, errShutdown2)
}

func TestStartScraping(t *testing.T) {
	t.Parallel()
	set := receivertest.NewNopSettings(receivertest.NopType)
	synctest.Test(t, func(t *testing.T) {
		var scrapeCount atomic.Int32
		scrapeFunc := func(context.Context, *Controller[component.Component], []component.Component) error {
			scrapeCount.Add(1)
			return nil
		}

		cfg := &ControllerConfig{CollectionInterval: time.Minute}
		ctrl := newTestControllerWithSettings(t, set, cfg, scrapeFunc)

		require.NoError(t, ctrl.Start(context.Background(), componenttest.NewNopHost()))
		synctest.Wait()
		assert.Equal(t, int32(1), scrapeCount.Load())

		time.Sleep(cfg.CollectionInterval)
		synctest.Wait()
		assert.Equal(t, int32(2), scrapeCount.Load())

		require.NoError(t, ctrl.Shutdown(context.Background()))
	})
}

func TestStartScrapingPropagatesContextValues(t *testing.T) {
	t.Parallel()
	set := receivertest.NewNopSettings(receivertest.NopType)
	synctest.Test(t, func(t *testing.T) {
		type contextKey struct{}
		const contextValue = "scrape-context-value"

		var gotValue atomic.Value
		scrapeFunc := func(ctx context.Context, _ *Controller[component.Component], _ []component.Component) error {
			gotValue.Store(ctx.Value(contextKey{}))
			return nil
		}

		cfg := &ControllerConfig{CollectionInterval: time.Minute}
		ctrl := newTestControllerWithSettings(t, set, cfg, scrapeFunc)

		ctx := context.WithValue(context.Background(), contextKey{}, contextValue)
		require.NoError(t, ctrl.Start(ctx, componenttest.NewNopHost()))
		synctest.Wait()

		assert.Equal(t, contextValue, gotValue.Load())
		require.NoError(t, ctrl.Shutdown(context.Background()))
	})
}

func TestStartScrapingWithInitialDelay(t *testing.T) {
	t.Parallel()
	set := receivertest.NewNopSettings(receivertest.NopType)
	synctest.Test(t, func(t *testing.T) {
		var scrapeCount atomic.Int32
		scrapeFunc := func(context.Context, *Controller[component.Component], []component.Component) error {
			scrapeCount.Add(1)
			return nil
		}

		cfg := &ControllerConfig{
			CollectionInterval: time.Minute,
			InitialDelay:       50 * time.Millisecond,
		}
		ctrl := newTestControllerWithSettings(t, set, cfg, scrapeFunc)

		require.NoError(t, ctrl.Start(context.Background(), componenttest.NewNopHost()))
		synctest.Wait()
		assert.Equal(t, int32(0), scrapeCount.Load())

		time.Sleep(cfg.InitialDelay)
		synctest.Wait()
		assert.Equal(t, int32(1), scrapeCount.Load())

		require.NoError(t, ctrl.Shutdown(context.Background()))
	})
}

func TestStartScrapingShutdownDuringInitialDelay(t *testing.T) {
	t.Parallel()

	var scraped atomic.Bool
	scrapeFunc := func(context.Context, *Controller[component.Component], []component.Component) error {
		scraped.Store(true)
		return nil
	}

	cfg := &ControllerConfig{
		CollectionInterval: time.Minute,
		InitialDelay:       time.Hour, // Very long delay — we'll shut down before it expires.
	}
	ctrl := newTestController(t, cfg, scrapeFunc)

	require.NoError(t, ctrl.Start(context.Background(), componenttest.NewNopHost()))
	// Shutdown immediately, which should cancel the initial delay wait.
	require.NoError(t, ctrl.Shutdown(context.Background()))

	assert.False(t, scraped.Load(), "scrapeFunc should not have been called")
}

func TestShutdownDuringHang(t *testing.T) {
	t.Parallel()

	// This test is a bug caused by select's randomness, so
	// we need more than one run for it to be nearly deterministic.
	set := receivertest.NewNopSettings(receivertest.NopType)
	for range 10 {
		synctest.Test(t, func(t *testing.T) {
			var hang atomic.Bool
			hangDone := make(chan struct{})
			var scrapes atomic.Int64
			scrapeFunc := func(context.Context, *Controller[component.Component], []component.Component) error {
				if hang.Load() {
					<-hangDone
				}
				scrapes.Add(1)
				return nil
			}

			cfg := &ControllerConfig{CollectionInterval: time.Minute}
			ctrl := newTestControllerWithSettings(t, set, cfg, scrapeFunc)

			require.NoError(t, ctrl.Start(context.Background(), componenttest.NewNopHost()))

			// Wait until the initial scrape has happened and force the next to hang.
			synctest.Wait()
			require.Equal(t, int64(1), scrapes.Load())
			hang.Store(true)

			// Wait until we are hung inside the scrapeFunc.
			time.Sleep(time.Minute)
			synctest.Wait()

			// And then make sc.done and sc.tickerCh ready.
			time.Sleep(time.Minute)
			var wg sync.WaitGroup
			wg.Go(func() {
				// This function blocks until shutdown occurs.
				require.NoError(t, ctrl.Shutdown(context.Background()))
			})

			// Wait until ctrl.Shutdown blocks on its wg, confirming it has closed sc.done.
			synctest.Wait()

			// Then stop the hanging scrape and wait for shutdown.
			close(hangDone)
			wg.Wait()

			require.Equal(t, int64(2), scrapes.Load(), "if we did a third scrape, we didn't respect shutdown")
		})
	}
}

func TestGetSettings(t *testing.T) {
	t.Parallel()

	sType := component.MustNewType("test_scraper")
	rSet := receivertest.NewNopSettings(receivertest.NopType)

	sSet := GetSettings(sType, rSet)

	assert.Equal(t, component.NewID(sType), sSet.ID)
	assert.Equal(t, rSet.BuildInfo, sSet.BuildInfo)
}

func TestScrapeFuncAppliesTimeout(t *testing.T) {
	t.Parallel()

	timeout := 5 * time.Second
	var deadline time.Time
	var hasDeadline bool
	scrapeFunc := func(ctx context.Context, _ *Controller[component.Component], _ []component.Component) error {
		deadline, hasDeadline = ctx.Deadline()
		return nil
	}

	cfg := &ControllerConfig{
		CollectionInterval: time.Minute,
		Timeout:            timeout,
	}
	ctrl := newTestController(t, cfg, scrapeFunc)

	require.NoError(t, ctrl.scrapeFunc(context.Background(), ctrl, ctrl.Scrapers))
	assert.True(t, hasDeadline)
	assert.WithinDuration(t, time.Now().Add(timeout), deadline, time.Second)
}

func TestScrapeFuncNoTimeout(t *testing.T) {
	t.Parallel()

	var hasDeadline bool
	scrapeFunc := func(ctx context.Context, _ *Controller[component.Component], _ []component.Component) error {
		_, hasDeadline = ctx.Deadline()
		return nil
	}

	cfg := &ControllerConfig{CollectionInterval: time.Minute}
	ctrl := newTestController(t, cfg, scrapeFunc)

	require.NoError(t, ctrl.scrapeFunc(context.Background(), ctrl, ctrl.Scrapers))
	assert.False(t, hasDeadline)
}

func TestScrapeFuncPropagatesParentCancellation(t *testing.T) {
	t.Parallel()

	var gotErr error
	scrapeFunc := func(ctx context.Context, _ *Controller[component.Component], _ []component.Component) error {
		gotErr = ctx.Err()
		return nil
	}

	cfg := &ControllerConfig{
		CollectionInterval: time.Minute,
		Timeout:            time.Hour,
	}
	ctrl := newTestController(t, cfg, scrapeFunc)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.NoError(t, ctrl.scrapeFunc(ctx, ctrl, ctrl.Scrapers))
	assert.ErrorIs(t, gotErr, context.Canceled)
}

func TestScrapeFuncReturnsError(t *testing.T) {
	t.Parallel()

	scrapeErr := errors.New("scrape failed")
	scrapeFunc := func(context.Context, *Controller[component.Component], []component.Component) error {
		return scrapeErr
	}

	cfg := &ControllerConfig{CollectionInterval: time.Minute}
	ctrl := newTestController(t, cfg, scrapeFunc)

	assert.ErrorIs(t, ctrl.scrapeFunc(context.Background(), ctrl, ctrl.Scrapers), scrapeErr)
}

// TestInitialDelayShiftsScheduleRatherThanFirstInterval guards against the
// ticker being created before the initial delay has elapsed. If it is, the
// delay eats into the first interval instead of shifting the whole schedule,
// and when the delay is at least as long as the interval a tick is already
// pending when the first scrape finishes, producing an immediate second scrape.
func TestInitialDelayShiftsScheduleRatherThanFirstInterval(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name         string
		initialDelay time.Duration
		interval     time.Duration
	}{
		{name: "delay shorter than interval", initialDelay: 400 * time.Millisecond, interval: time.Second},
		{name: "delay equal to interval", initialDelay: time.Second, interval: time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			set := receivertest.NewNopSettings(receivertest.NopType)
			synctest.Test(t, func(t *testing.T) {
				var scrapeCount atomic.Int32
				scrapeFunc := func(context.Context, *Controller[component.Component], []component.Component) error {
					scrapeCount.Add(1)
					return nil
				}

				cfg := &ControllerConfig{CollectionInterval: tc.interval, InitialDelay: tc.initialDelay}
				ctrl := newTestControllerWithSettings(t, set, cfg, scrapeFunc)
				require.NoError(t, ctrl.Start(context.Background(), componenttest.NewNopHost()))

				time.Sleep(tc.initialDelay)
				synctest.Wait()
				require.Equal(t, int32(1), scrapeCount.Load(), "first scrape should happen once the initial delay elapses")

				// Just before one full interval after the first scrape there
				// must still be only that one scrape.
				time.Sleep(tc.interval - time.Millisecond)
				synctest.Wait()
				assert.Equal(t, int32(1), scrapeCount.Load(),
					"second scrape came early: the ticker was started before the initial delay elapsed")

				time.Sleep(2 * time.Millisecond)
				synctest.Wait()
				assert.Equal(t, int32(2), scrapeCount.Load(), "second scrape should happen one interval after the first")

				require.NoError(t, ctrl.Shutdown(context.Background()))
			})
		})
	}
}
