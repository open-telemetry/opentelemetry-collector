// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// package controller provides functionality used in scraperhelper and xscraperhelper.

package controller // import "go.opentelemetry.io/collector/scraper/scraperhelper/internal/controller"

import (
	"context"
	"sync"
	"time"

	"go.uber.org/multierr"
	"go.uber.org/zap"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/receiver/receiverhelper"
	"go.opentelemetry.io/collector/scraper"
)

// ScraperGroup is a set of scrapers that share a collection interval, and so
// share a single ticker. Scrapers in one group are scraped together on every
// tick, which is what lets the signal-specific scrape functions keep emitting
// one batch per tick.
type ScraperGroup[T component.Component] struct {
	// Interval is the collection interval for this group. A non-positive value
	// means the controller's configured CollectionInterval, so a caller that
	// does not care about per-scraper intervals can leave it unset.
	Interval time.Duration
	Scrapers []T
}

type Controller[T component.Component] struct {
	collectionInterval time.Duration
	initialDelay       time.Duration
	Timeout            time.Duration

	// Scrapers is every scraper the controller drives, across all groups. It is
	// used for start, shutdown and for callers that do not group.
	Scrapers []T
	groups   []ScraperGroup[T]

	scrapeFunc func(context.Context, *Controller[T], []T) error
	tickerCh   <-chan time.Time

	done chan struct{}
	wg   sync.WaitGroup

	Obsrecv *receiverhelper.ObsReport
}

// NewController creates a Controller that drives every scraper on the
// collection interval from cfg.
func NewController[T component.Component](
	cfg *ControllerConfig,
	rSet receiver.Settings,
	scrapers []T,
	scrapeFunc func(context.Context, *Controller[T], []T) error,
	tickerCh <-chan time.Time,
) (*Controller[T], error) {
	return NewGroupedController(cfg, rSet, []ScraperGroup[T]{{Scrapers: scrapers}}, scrapeFunc, tickerCh)
}

// NewGroupedController creates a Controller that gives each group its own
// ticker, so that scrapers with different collection intervals are scraped
// independently. Observability is reported under the receiver as a whole,
// regardless of how many groups there are.
func NewGroupedController[T component.Component](
	cfg *ControllerConfig,
	rSet receiver.Settings,
	groups []ScraperGroup[T],
	scrapeFunc func(context.Context, *Controller[T], []T) error,
	tickerCh <-chan time.Time,
) (*Controller[T], error) {
	obsrecv, err := receiverhelper.NewObsReport(receiverhelper.ObsReportSettings{
		ReceiverID:             rSet.ID,
		Transport:              "",
		ReceiverCreateSettings: rSet,
	})
	if err != nil {
		return nil, err
	}

	// Keep the caller's slice as-is when there is only one group, which is every
	// caller that does not use per-scraper intervals.
	var all []T
	if len(groups) == 1 {
		all = groups[0].Scrapers
	} else {
		for _, g := range groups {
			all = append(all, g.Scrapers...)
		}
	}

	cs := &Controller[T]{
		collectionInterval: cfg.CollectionInterval,
		initialDelay:       cfg.InitialDelay,
		Timeout:            cfg.Timeout,
		Scrapers:           all,
		groups:             groups,
		scrapeFunc:         scrapeFunc,
		done:               make(chan struct{}),
		tickerCh:           tickerCh,
		Obsrecv:            obsrecv,
	}

	if cfg.Timeout > 0 {
		cs.scrapeFunc = func(ctx context.Context, c *Controller[T], scrapers []T) error {
			ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
			defer cancel()
			return scrapeFunc(ctx, c, scrapers)
		}
	}

	return cs, nil
}

// Start the receiver, invoked during service start.
func (sc *Controller[T]) Start(ctx context.Context, host component.Host) error {
	// Scrapers are started before any ticker goroutine runs, and one at a time,
	// because scrapers can share state that is written during start.
	for _, scrp := range sc.Scrapers {
		if err := scrp.Start(ctx, host); err != nil {
			return err
		}
	}

	sc.startScraping(ctx)
	return nil
}

// Shutdown the receiver, invoked during service shutdown.
func (sc *Controller[T]) Shutdown(ctx context.Context) error {
	// Signal every group's goroutine to stop.
	close(sc.done)
	sc.wg.Wait()
	var errs error
	for _, scrp := range sc.Scrapers {
		errs = multierr.Append(errs, scrp.Shutdown(ctx))
	}

	return errs
}

// startScraping starts one ticker per group, so that groups with different
// collection intervals are scraped independently of one another.
func (sc *Controller[T]) startScraping(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)

	// An injected ticker channel is a test hook with a single channel: sharing
	// it between groups would split its ticks between them, so every scraper is
	// driven together from it instead.
	if sc.tickerCh != nil {
		sc.wg.Go(func() {
			sc.scrapeUntilDone(ctx, sc.Scrapers, sc.tickerCh)
		})
		return
	}

	for _, g := range sc.groups {
		interval := g.Interval
		if interval <= 0 {
			interval = sc.collectionInterval
		}
		scrapers := g.Scrapers
		sc.wg.Go(func() {
			// Created inside the goroutine so that it is stopped by the same
			// defer that the scrape loop returns through.
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			sc.scrapeUntilDone(ctx, scrapers, ticker.C)
		})
	}
}

// scrapeUntilDone scrapes the given scrapers on every tick of tickerCh until
// the controller is shut down.
func (sc *Controller[T]) scrapeUntilDone(ctx context.Context, scrapers []T, tickerCh <-chan time.Time) {
	if sc.initialDelay > 0 {
		select {
		case <-time.After(sc.initialDelay):
		case <-sc.done:
			return
		}
	}

	for {
		// Call scrape method immediately to ensure
		// that scrapers start from when the component starts
		// instead of waiting for the full duration to start.
		_ = sc.scrapeFunc(ctx, sc, scrapers)

		// If sc.scrapeFunc is delayed, tickerCh and sc.done
		// can both be ready and, without this, we aren't
		// guaranteed to shutdown.
		select {
		case <-sc.done:
			return
		default:
		}

		select {
		case <-tickerCh:
		case <-sc.done:
			return
		}
	}
}

func GetSettings(sType component.Type, rSet receiver.Settings) scraper.Settings {
	id := component.NewID(sType)
	telemetry := rSet.TelemetrySettings
	telemetry.Logger = telemetry.Logger.With(zap.String("scraper", id.String()))
	return scraper.Settings{
		ID:                id,
		TelemetrySettings: telemetry,
		BuildInfo:         rSet.BuildInfo,
	}
}
