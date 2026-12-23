// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package debugexporter // import "go.opentelemetry.io/collector/exporter/debugexporter"

import (
	"errors"
	"fmt"

	"go.opentelemetry.io/collector/config/configtelemetry"
)

// supportedLevels in this exporter's configuration.
// configtelemetry.LevelNone and other future values are not supported.
var supportedLevels map[configtelemetry.Level]struct{} = map[configtelemetry.Level]struct{}{
	configtelemetry.LevelBasic:    {},
	configtelemetry.LevelNormal:   {},
	configtelemetry.LevelDetailed: {},
}

// validateConfig checks if the exporter configuration is valid.
func validateConfig(cfg *Config) error {
	if _, ok := supportedLevels[cfg.Verbosity]; !ok {
		return fmt.Errorf("verbosity level %q is not supported", cfg.Verbosity)
	}

	// output_paths is only used when use_internal_logger is false
	// If set when use_internal_logger is true, it would be ignored, which is confusing
	if cfg.UseInternalLogger && cfg.OutputPaths != nil {
		return errors.New("output_paths is not supported when use_internal_logger is true")
	}

	// If use_internal_logger is false and output_paths is explicitly set to empty, error
	// (nil output_paths will default to ["stdout"] in createCustomLogger)
	if !cfg.UseInternalLogger && cfg.OutputPaths != nil && len(cfg.OutputPaths) == 0 {
		return errors.New("output_paths must not be empty when use_internal_logger is false")
	}

	return nil
}
