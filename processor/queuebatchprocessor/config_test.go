// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatchprocessor

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
)

func TestUnmarshalConfig(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config.yaml"))
	require.NoError(t, err)
	cfg := NewFactory().CreateDefaultConfig()
	require.NoError(t, cm.Unmarshal(&cfg))
	assert.Equal(t, NewFactory().CreateDefaultConfig(), cfg)
}

func TestUnmarshalConfigPropagatesSizerToBatch(t *testing.T) {
	conf := confmap.NewFromStringMap(map[string]any{
		"sizer": "bytes",
		"batch": map[string]any{
			"min_size": 1,
		},
	})
	cfg := NewFactory().CreateDefaultConfig().(*Config)
	require.NoError(t, conf.Unmarshal(cfg))
	assert.Equal(t, exporterhelper.RequestSizerTypeBytes, cfg.Sizer)
	assert.Equal(t, exporterhelper.RequestSizerTypeBytes, cfg.Batch.Get().Sizer)
}

func TestUnmarshalConfigPreservesBatchSizer(t *testing.T) {
	conf := confmap.NewFromStringMap(map[string]any{
		"sizer": "bytes",
		"batch": map[string]any{
			"sizer":    "items",
			"min_size": 1,
		},
	})
	cfg := NewFactory().CreateDefaultConfig().(*Config)
	require.NoError(t, conf.Unmarshal(cfg))
	assert.Equal(t, exporterhelper.RequestSizerTypeBytes, cfg.Sizer)
	assert.Equal(t, exporterhelper.RequestSizerTypeItems, cfg.Batch.Get().Sizer)
}
