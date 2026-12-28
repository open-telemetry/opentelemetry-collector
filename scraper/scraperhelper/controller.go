// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package scraperhelper // import "go.opentelemetry.io/collector/scraper/scraperhelper"

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/scraper"
	"go.opentelemetry.io/collector/scraper/scrapererror"
	"go.opentelemetry.io/collector/scraper/scraperhelper/internal/controller"
)

// ControllerOption apply changes to internal options.
type ControllerOption interface {
	apply(*controllerOptions)
}

type optionFunc func(*controllerOptions)

func (of optionFunc) apply(e *controllerOptions) {
	of(e)
}

// AddMetricsScraper configures the scraper.Metrics to be called with the
// specified options, and at the specified collection interval.
//
// Observability information will be reported, and the scraped metrics
// will be passed to the next consumer.
func AddMetricsScraper(t component.Type, sc scraper.Metrics) ControllerOption {
	f := scraper.NewFactory(t, nil,
		scraper.WithMetrics(func(context.Context, scraper.Settings, component.Config) (scraper.Metrics, error) {
			return sc, nil
		}, component.StabilityLevelAlpha))
	return AddFactoryWithConfig(f, nil)
}

// AddFactoryWithConfig configures the scraper.Factory and associated config that
// will be used to create a new scraper. The created scraper will be called with
// the specified options, and at the specified collection interval.
//
// Observability information will be reported, and the scraped metrics
// will be passed to the next consumer.
func AddFactoryWithConfig(f scraper.Factory, cfg component.Config) ControllerOption {
	return AddFactory(f, cfg)
}

// AddFactory configures the scraper.Factory and associated config that will be
// used to create a new scraper, together with any per-scraper options.
//
// Observability information will be reported, and the scraped data will be
// passed to the next consumer.
func AddFactory(f scraper.Factory, cfg component.Config, opts ...ScraperOption) ControllerOption {
	return optionFunc(func(o *controllerOptions) {
		fwc := factoryWithConfig{f: f, cfg: cfg}
		for _, opt := range opts {
			opt.applyScraper(&fwc)
		}
		o.factoriesWithConfig = append(o.factoriesWithConfig, fwc)
	})
}

// ScraperOption configures how the controller schedules a single scraper. It is
// passed to AddFactory, unlike ControllerOption, which configures the
// controller as a whole.
type ScraperOption interface {
	applyScraper(*factoryWithConfig)
}

type scraperOptionFunc func(*factoryWithConfig)

func (sof scraperOptionFunc) applyScraper(fwc *factoryWithConfig) {
	sof(fwc)
}

// WithCollectionInterval scrapes the scraper on its own collection interval
// rather than the controller's. A non-positive interval means the controller's
// ControllerConfig.CollectionInterval, which is also what a scraper added
// without this option is scraped on.
//
// Scrapers that end up on the same interval share a ticker and are scraped
// together, so they are still emitted in a single batch. Only a scraper on a
// different interval is scheduled separately. A controller whose scrapers all
// resolve to one interval behaves exactly as it would without this option.
//
// Scrapers on different intervals are scraped concurrently, so a scraper that
// shares mutable state with another must guard it. The interval is ignored when
// WithTickerChannel is used.
func WithCollectionInterval(interval time.Duration) ScraperOption {
	return scraperOptionFunc(func(fwc *factoryWithConfig) {
		fwc.interval = interval
	})
}

// WithTickerChannel allows you to override the scraper controller's ticker
// channel to specify when scrape is called. This is only expected to be
// used by tests.
//
// A single channel cannot drive several collection intervals, so this overrides
// any per-scraper interval set with WithCollectionInterval: every scraper is
// scraped together on each tick of the given channel.
func WithTickerChannel(tickerCh <-chan time.Time) ControllerOption {
	return optionFunc(func(o *controllerOptions) {
		o.tickerCh = tickerCh
	})
}

type factoryWithConfig struct {
	f   scraper.Factory
	cfg component.Config
	// interval is the scraper's own collection interval; non-positive means the
	// controller's.
	interval time.Duration
}

type controllerOptions struct {
	tickerCh            <-chan time.Time
	factoriesWithConfig []factoryWithConfig
}

// NewLogsController creates a receiver.Logs with the configured options, that can control multiple scraper.Logs.
func NewLogsController(cfg *ControllerConfig,
	rSet receiver.Settings,
	nextConsumer consumer.Logs,
	options ...ControllerOption,
) (receiver.Logs, error) {
	co := getOptions(options)
	byInterval := make(map[time.Duration][]scraper.Logs, len(co.factoriesWithConfig))
	for _, fwc := range co.factoriesWithConfig {
		set := controller.GetSettings(fwc.f.Type(), rSet)
		s, err := fwc.f.CreateLogs(context.Background(), set, fwc.cfg)
		if err != nil {
			return nil, err
		}
		s, err = wrapObsLogs(s, rSet.ID, set.ID, set.TelemetrySettings)
		if err != nil {
			return nil, err
		}
		interval := resolveScrapeInterval(fwc.interval, cfg.CollectionInterval)
		byInterval[interval] = append(byInterval[interval], s)
	}
	return controller.NewGroupedController[scraper.Logs](
		cfg, rSet, intervalGroups(byInterval), func(ctx context.Context, c *controller.Controller[scraper.Logs], scrapers []scraper.Logs) error {
			return scrapeLogs(ctx, c, scrapers, nextConsumer)
		}, co.tickerCh,
	)
}

// NewMetricsController creates a receiver.Metrics with the configured options, that can control multiple scraper.Metrics.
func NewMetricsController(cfg *ControllerConfig,
	rSet receiver.Settings,
	nextConsumer consumer.Metrics,
	options ...ControllerOption,
) (receiver.Metrics, error) {
	co := getOptions(options)
	byInterval := make(map[time.Duration][]scraper.Metrics, len(co.factoriesWithConfig))
	for _, fwc := range co.factoriesWithConfig {
		set := controller.GetSettings(fwc.f.Type(), rSet)
		s, err := fwc.f.CreateMetrics(context.Background(), set, fwc.cfg)
		if err != nil {
			return nil, err
		}
		s, err = wrapObsMetrics(s, rSet.ID, set.ID, set.TelemetrySettings)
		if err != nil {
			return nil, err
		}
		interval := resolveScrapeInterval(fwc.interval, cfg.CollectionInterval)
		byInterval[interval] = append(byInterval[interval], s)
	}
	return controller.NewGroupedController[scraper.Metrics](
		cfg, rSet, intervalGroups(byInterval), func(ctx context.Context, c *controller.Controller[scraper.Metrics], scrapers []scraper.Metrics) error {
			return scrapeMetrics(ctx, c, scrapers, nextConsumer)
		}, co.tickerCh,
	)
}

func scrapeLogs(ctx context.Context, c *controller.Controller[scraper.Logs], scrapers []scraper.Logs, nextConsumer consumer.Logs) error {
	var errs []error
	logs := plog.NewLogs()
	for i := range scrapers {
		md, err := scrapers[i].ScrapeLogs(ctx)
		if err != nil {
			errs = append(errs, err)
			if !scrapererror.IsPartialScrapeError(err) {
				continue
			}
		}
		md.ResourceLogs().MoveAndAppendTo(logs.ResourceLogs())
	}

	logRecordCount := logs.LogRecordCount()
	ctx = c.Obsrecv.StartLogsOp(ctx)
	err := nextConsumer.ConsumeLogs(ctx, logs)
	c.Obsrecv.EndLogsOp(ctx, "", logRecordCount, err)
	return errors.Join(append(errs, err)...)
}

func scrapeMetrics(ctx context.Context, c *controller.Controller[scraper.Metrics], scrapers []scraper.Metrics, nextConsumer consumer.Metrics) error {
	var errs []error
	metrics := pmetric.NewMetrics()
	for i := range scrapers {
		md, err := scrapers[i].ScrapeMetrics(ctx)
		if err != nil {
			errs = append(errs, err)
			if !scrapererror.IsPartialScrapeError(err) {
				continue
			}
		}
		md.ResourceMetrics().MoveAndAppendTo(metrics.ResourceMetrics())
	}

	dataPointCount := metrics.DataPointCount()
	ctx = c.Obsrecv.StartMetricsOp(ctx)
	err := nextConsumer.ConsumeMetrics(ctx, metrics)
	c.Obsrecv.EndMetricsOp(ctx, "", dataPointCount, err)
	return errors.Join(append(errs, err)...)
}

func getOptions(options []ControllerOption) controllerOptions {
	co := controllerOptions{}
	for _, op := range options {
		op.apply(&co)
	}
	return co
}

// resolveScrapeInterval returns the interval a scraper is scraped on: its own
// when it has one, and the controller's otherwise. Resolving before grouping is
// what lets a scraper that sets no interval of its own share a ticker, and so a
// batch, with one that sets the controller's interval outright.
func resolveScrapeInterval(interval, controllerInterval time.Duration) time.Duration {
	if interval <= 0 {
		return controllerInterval
	}
	return interval
}

// intervalGroups turns scrapers keyed by collection interval into controller
// groups, so that each distinct interval gets its own ticker while scrapers on
// the same interval keep being scraped together. Groups are ordered by interval
// so that a given set of scrapers always produces the same controller layout.
func intervalGroups[T component.Component](byInterval map[time.Duration][]T) []controller.ScraperGroup[T] {
	groups := make([]controller.ScraperGroup[T], 0, len(byInterval))
	for _, interval := range slices.Sorted(maps.Keys(byInterval)) {
		groups = append(groups, controller.ScraperGroup[T]{Interval: interval, Scrapers: byInterval[interval]})
	}
	return groups
}
