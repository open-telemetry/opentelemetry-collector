// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelconftelemetry // import "go.opentelemetry.io/collector/service/telemetry/otelconftelemetry"

import (
	"context"

	xotelconf "go.opentelemetry.io/contrib/otelconf/x"
	noopmetric "go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/zap"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configtelemetry"
	"go.opentelemetry.io/collector/service/internal/metadata"
	"go.opentelemetry.io/collector/service/telemetry"
	"go.opentelemetry.io/collector/service/telemetry/otelconftelemetry/internal/migration"
)

func createMeterProvider(
	ctx context.Context,
	set telemetry.MeterSettings,
	componentConfig component.Config,
) (telemetry.MeterProvider, error) {
	cfg := componentConfig.(*Config)
	if cfg.Metrics.MigratedFromV02 {
		set.Logger.Warn("Telemetry metrics configuration is using the deprecated v0.2.0 Declarative Configuration format, please migrate to the v0.3.0 format",
			zap.String("url", "https://opentelemetry.io/docs/specs/otel/configuration/#declarative-configuration"))
	}
	if cfg.Metrics.MigratedFromV03 && metadata.PkgServiceTelemetryV1SchemaFeatureGate.IsEnabled() {
		set.Logger.Warn("Telemetry metrics configuration is using the deprecated v0.3.0 Declarative Configuration format, please migrate to the v1.2.0 format",
			zap.String("url", "https://opentelemetry.io/docs/specs/otel/configuration/#declarative-configuration"))
	}
	if cfg.Metrics.Level == configtelemetry.LevelNone {
		set.Logger.Info("Internal metrics telemetry disabled")
		return noopMeterProvider{MeterProvider: noopmetric.NewMeterProvider()}, nil
	} else if cfg.Metrics.Views == nil && set.DefaultViews != nil {
		views, err := migration.ViewsV030ToV120(set.DefaultViews(cfg.Metrics.Level))
		if err != nil {
			return nil, err
		}
		cfg.Metrics.Views = views
	}

	resourceConfig, err := createFixedResourceConfig(set.Resource, set.SchemaURL)
	if err != nil {
		return nil, err
	}

	mpConfig := cfg.Metrics.MeterProvider
	sdk, err := xotelconf.NewSDK(xotelconf.WithContext(ctx), xotelconf.WithOpenTelemetryConfiguration(xotelconf.OpenTelemetryConfiguration{
		Resource:      resourceConfig,
		MeterProvider: &mpConfig,
	}))
	if err != nil {
		return nil, err
	}
	return sdk.MeterProvider().(telemetry.MeterProvider), nil
}

type noopMeterProvider struct {
	noopmetric.MeterProvider
}

func (noopMeterProvider) Shutdown(context.Context) error {
	return nil
}
