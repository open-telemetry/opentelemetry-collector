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
	return optionFunc(func(o *controllerOptions) {
		o.factoriesWithConfig = append(o.factoriesWithConfig, factoryWithConfig{f: f, cfg: cfg})
	})
}

// AddFactoryWithConfigAndInterval is AddFactoryWithConfig, except that the
// created scraper is scraped on its own collection interval rather than the
// controller's. A non-positive interval means the controller's
// ControllerConfig.CollectionInterval.
//
// Scrapers that end up on the same interval share a ticker and are scraped
// together, so they are still emitted in a single batch. Only a scraper on a
// different interval is scheduled separately. A controller whose scrapers all
// resolve to one interval behaves exactly as it would without this option.
func AddFactoryWithConfigAndInterval(f scraper.Factory, cfg component.Config, interval time.Duration) ControllerOption {
	return optionFunc(func(o *controllerOptions) {
		o.factoriesWithConfig = append(o.factoriesWithConfig,
			factoryWithConfig{f: f, cfg: cfg, interval: interval})
	})
}

// WithTickerChannel allows you to override the scraper controller's ticker
// channel to specify when scrape is called. This is only expected to be
// used by tests.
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
	byInterval := newIntervalGrouper[scraper.Logs](len(co.factoriesWithConfig))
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
		byInterval.add(fwc.interval, s)
	}
	return controller.NewGroupedController[scraper.Logs](
		cfg, rSet, byInterval.groups(), func(ctx context.Context, c *controller.Controller[scraper.Logs], scrapers []scraper.Logs) error {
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
	byInterval := newIntervalGrouper[scraper.Metrics](len(co.factoriesWithConfig))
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
		byInterval.add(fwc.interval, s)
	}
	return controller.NewGroupedController[scraper.Metrics](
		cfg, rSet, byInterval.groups(), func(ctx context.Context, c *controller.Controller[scraper.Metrics], scrapers []scraper.Metrics) error {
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

// intervalGrouper collects scrapers into groups that share a collection
// interval, so that each distinct interval gets its own ticker and scrapers on
// the same interval keep being scraped together.
type intervalGrouper[T component.Component] struct {
	byInterval map[time.Duration][]T
}

func newIntervalGrouper[T component.Component](hint int) *intervalGrouper[T] {
	return &intervalGrouper[T]{byInterval: make(map[time.Duration][]T, hint)}
}

// add places a scraper in the group for its interval. Non-positive intervals
// all mean "the controller's interval", so they are normalised to one key and
// share a single group.
func (g *intervalGrouper[T]) add(interval time.Duration, s T) {
	if interval < 0 {
		interval = 0
	}
	g.byInterval[interval] = append(g.byInterval[interval], s)
}

// groups returns the groups ordered by interval, so that a given set of
// scrapers always produces the same controller layout.
func (g *intervalGrouper[T]) groups() []controller.ScraperGroup[T] {
	out := make([]controller.ScraperGroup[T], 0, len(g.byInterval))
	for _, interval := range slices.Sorted(maps.Keys(g.byInterval)) {
		out = append(out, controller.ScraperGroup[T]{Interval: interval, Scrapers: g.byInterval[interval]})
	}
	return out
}
