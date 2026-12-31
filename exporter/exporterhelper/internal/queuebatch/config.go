// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatch // import "go.opentelemetry.io/collector/exporter/exporterhelper/internal/queuebatch"

import (
	"errors"
	"fmt"
	"strings"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/metadata"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
)

func (cfg *Config) Unmarshal(conf *confmap.Conf) error {
	if err := conf.Unmarshal(cfg); err != nil {
		return err
	}

	// If all of the following hold:
	// 1. the sizer is set,
	// 2. the batch sizer is not set,
	// 3. the batch section is nonempty, and
	// 4. the batch Optional has a value,
	// then use the same value as the queue sizer.
	if conf.IsSet("sizer") && !conf.IsSet("batch::sizer") && conf.IsSet("batch") && conf.Get("batch") != nil && cfg.Batch.HasValue() {
		cfg.Batch.Get().Sizer = cfg.Sizer
	}
	return nil
}

// validateConfig implements Config validation that cannot
// be expressed with config schema rules
func validateConfig(cfg *Config) error {
	if len(cfg.RequestMiddlewares) > 0 && !metadata.PkgExporterhelperRequestMiddlewareFeatureGate.IsEnabled() {
		return errors.New("request_middlewares requires the pkg.exporterhelper.RequestMiddleware feature gate")
	}
	seen := make(map[component.ID]struct{}, len(cfg.RequestMiddlewares))
	for _, id := range cfg.RequestMiddlewares {
		if _, exists := seen[id]; exists {
			return fmt.Errorf("duplicate request middleware ID %q", id)
		}
		seen[id] = struct{}{}
	}
	// Only support request sizer for persistent queue at this moment.
	if cfg.StorageID.HasValue() && cfg.WaitForResult {
		return errors.New("`wait_for_result` is not supported with a persistent queue configured with `storage`")
	}

	if cfg.Batch.HasValue() && cfg.Batch.Get().Sizer == cfg.Sizer {
		// Avoid situations where the queue is not able to hold any data.
		if cfg.Batch.Get().MinSize > cfg.QueueSize {
			return errors.New("`min_size` must be less than or equal to `queue_size`")
		}
	}

	return nil
}

func getDefaultSizer() request.SizerType {
	return request.SizerTypeItems
}

// validateBatchConfig implements BatchConfig validation that cannot
// be expressed with config schema rules
func validateBatchConfig(cfg *BatchConfig) error {
	// Only support items or bytes sizer for batch at this moment.
	if cfg.Sizer != request.SizerTypeItems && cfg.Sizer != request.SizerTypeBytes {
		return fmt.Errorf("`batch` supports only `items` or `bytes` sizer, found %q", cfg.Sizer.String())
	}
	if cfg.MaxSize > 0 && cfg.MaxSize < cfg.MinSize {
		return fmt.Errorf("`max_size` (%d) must be greater or equal to `min_size` (%d)", cfg.MaxSize, cfg.MinSize)
	}
	return nil
}

// validateMetadataKeys validates PartitionConfig.metadata_keys for duplicates (case-insensitive)
func validateMetadataKeys(metadataKeys []string) error {
	uniq := map[string]bool{}
	for _, k := range metadataKeys {
		l := strings.ToLower(k)
		if _, has := uniq[l]; has {
			return fmt.Errorf("duplicate entry in metadata_keys: %q (case-insensitive)", l)
		}
		uniq[l] = true
	}
	return nil
}
