// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol // import "go.opentelemetry.io/collector/otelcol"

import (
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/otelcol/internal/receiverextensions"
)

// validateConfig validates cfg and then the extension references of the
// receivers it uses.
func validateConfig(cfg *Config, factories Factories) error {
	if err := confmap.Validate(cfg); err != nil {
		return err
	}
	return receiverextensions.Validate(cfg.Receivers, cfg.Extensions, cfg.Service.Extensions, cfg.Service.Pipelines, factories.Receivers)
}
