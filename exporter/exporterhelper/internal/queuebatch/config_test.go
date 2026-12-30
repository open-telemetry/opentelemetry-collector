// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatch

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configstorage"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
)

func TestConfig_Validate(t *testing.T) {
	cfg := newTestConfig()
	require.NoError(t, confmap.Validate(cfg))

	storageID := configstorage.ID(component.MustNewID("test"))
	cfg = newTestConfig()
	cfg.WaitForResult = true
	cfg.StorageID = configoptional.Some(storageID)
	require.EqualError(t, confmap.Validate(cfg), "`wait_for_result` is not supported with a persistent queue configured with `storage`")

	cfg = newTestConfig()
	cfg.QueueSize = cfg.Batch.Get().MinSize - 1
	require.EqualError(t, confmap.Validate(cfg), "`min_size` must be less than or equal to `queue_size`")

	cfg = newTestConfig()
	cfg.Batch.Get().Sizer = request.SizerType{}
	require.EqualError(t, confmap.Validate(cfg), "batch: `batch` supports only `items` or `bytes` sizer, found \"\"")

	cfg = newTestConfig()
	cfg.Sizer = request.SizerTypeBytes
	require.NoError(t, confmap.Validate(cfg))
}

func TestBatchConfig_Validate_MetadataKeys(t *testing.T) {
	t.Run("no duplicates - valid", func(t *testing.T) {
		cfg := newTestBatchConfig()
		cfg.Partition.MetadataKeys = []string{"key1", "key2", "key3"}
		require.NoError(t, confmap.Validate(cfg))
	})

	t.Run("duplicate keys mixed case - invalid", func(t *testing.T) {
		cfg := newTestBatchConfig()
		cfg.Partition.MetadataKeys = []string{"Key1", "kEy1", "key2"}
		err := confmap.Validate(cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "duplicate entry in metadata_keys")
		assert.Contains(t, err.Error(), "key1")
		assert.Contains(t, err.Error(), "case-insensitive")
	})

	t.Run("empty metadata_keys - valid", func(t *testing.T) {
		cfg := newTestBatchConfig()
		cfg.Partition.MetadataKeys = []string{}
		require.NoError(t, confmap.Validate(cfg))
	})

	t.Run("nil metadata_keys - valid", func(t *testing.T) {
		cfg := newTestBatchConfig()
		cfg.Partition.MetadataKeys = nil
		require.NoError(t, confmap.Validate(cfg))
	})

	t.Run("multiple duplicates - reports first duplicate", func(t *testing.T) {
		cfg := newTestBatchConfig()
		cfg.Partition.MetadataKeys = []string{"key1", "key2", "key1", "key2"}
		err := confmap.Validate(cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "duplicate entry in metadata_keys")
		assert.Contains(t, err.Error(), "key1")
	})

	t.Run("positive idle_timeout - valid", func(t *testing.T) {
		cfg := newTestBatchConfig()
		cfg.Partition.IdleTimeout = 30 * time.Second
		require.NoError(t, confmap.Validate(cfg))
	})

	t.Run("zero idle_timeout - invalid", func(t *testing.T) {
		cfg := newTestBatchConfig()
		cfg.Partition.IdleTimeout = 0
		err := confmap.Validate(cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "idle_timeout value must be greater than 0")
	})

	t.Run("negative idle_timeout - invalid", func(t *testing.T) {
		cfg := newTestBatchConfig()
		cfg.Partition.IdleTimeout = -1 * time.Second
		err := confmap.Validate(cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "idle_timeout value must be greater than 0")
	})
}

func TestNewDefaultBatchConfig(t *testing.T) {
	cfg := NewDefaultBatchConfig()
	require.NoError(t, confmap.Validate(cfg))
	assert.Equal(t, 10000, cfg.Partition.CacheSize)
	assert.Equal(t, 90*time.Second, cfg.Partition.IdleTimeout)
}

func TestBatchConfig_Validate(t *testing.T) {
	cfg := newTestBatchConfig()
	require.NoError(t, confmap.Validate(cfg))

	cfg = newTestBatchConfig()
	cfg.Sizer = request.SizerTypeRequests
	require.EqualError(t, confmap.Validate(cfg), "`batch` supports only `items` or `bytes` sizer, found \"requests\"")

	cfg = newTestBatchConfig()
	cfg.Sizer = request.SizerType{}
	require.EqualError(t, confmap.Validate(cfg), "`batch` supports only `items` or `bytes` sizer, found \"\"")

	cfg = newTestBatchConfig()
	cfg.MinSize = 2048
	cfg.MaxSize = 1024
	require.EqualError(t, confmap.Validate(cfg), "`max_size` (1024) must be greater or equal to `min_size` (2048)")
}

func newTestBatchConfig() BatchConfig {
	return BatchConfig{
		FlushTimeout: 200 * time.Millisecond,
		Sizer:        request.SizerTypeItems,
		MinSize:      2048,
		MaxSize:      0,
		Partition:    NewDefaultPartitionConfig(),
	}
}

func TestUnmarshal(t *testing.T) {
	newBaseCfg := func() configoptional.Optional[Config] {
		return configoptional.Some(Config{
			Sizer:        request.SizerTypeRequests,
			NumConsumers: 10,
			QueueSize:    1_000,
			Batch:        configoptional.Default(NewDefaultBatchConfig()),
		})
	}
	tests := []struct {
		path        string
		expectedErr string
		expectedCfg func() configoptional.Optional[Config]
	}{
		{
			path: "batch_set_empty_explicit_sizer.yaml",
			expectedCfg: func() configoptional.Optional[Config] {
				cfg := newBaseCfg()
				cfg.Get().Sizer = request.SizerTypeBytes
				// Batch is set, sizer is not overridden
				cfg.Get().Batch.GetOrInsertDefault()
				return cfg
			},
		},
		{
			path: "batch_set_empty_no_explicit_sizer.yaml",
			expectedCfg: func() configoptional.Optional[Config] {
				cfg := newBaseCfg()
				cfg.Get().Batch.GetOrInsertDefault()
				return cfg
			},
		},
		{
			path: "batch_set_nonempty_explicit_sizer.yaml",
			expectedCfg: func() configoptional.Optional[Config] {
				cfg := newBaseCfg()
				cfg.Get().Sizer = request.SizerTypeBytes
				cfg.Get().QueueSize = 2000
				cfg.Get().Batch = configoptional.Some(BatchConfig{
					FlushTimeout: 200 * time.Millisecond,
					// Sizer has been overridden by parent sizer
					Sizer:     request.SizerTypeBytes,
					MinSize:   100,
					Partition: NewDefaultPartitionConfig(),
				})
				return cfg
			},
		},
		{
			path: "batch_set_nonempty_no_explicit_sizer.yaml",
			expectedCfg: func() configoptional.Optional[Config] {
				cfg := newBaseCfg()
				cfg.Get().QueueSize = 2000
				cfg.Get().Batch = configoptional.Some(BatchConfig{
					FlushTimeout: 200 * time.Millisecond,
					// Sizer has NOT been overridden by parent sizer
					Sizer:     request.SizerTypeItems,
					MinSize:   100,
					Partition: NewDefaultPartitionConfig(),
				})
				return cfg
			},
		},
		{
			path: "batch_unset.yaml",
			// Batch remains unset, sizer override does not apply.
			expectedCfg: newBaseCfg,
		},
		{
			path: "batch_disabled_explicit_sizer.yaml",
			// Batch is explicitly disabled. Sizer inheritance must not
			// panic and Batch must remain absent.
			expectedCfg: func() configoptional.Optional[Config] {
				cfg := newBaseCfg()
				cfg.Get().Batch = configoptional.None[BatchConfig]()
				return cfg
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			cm, err := confmaptest.LoadConf(filepath.Join("testdata", tt.path))
			require.NoError(t, err)

			cfg := newBaseCfg()
			err = cm.Unmarshal(&cfg)
			if tt.expectedErr != "" {
				assert.ErrorContains(t, err, tt.expectedErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.expectedCfg(), cfg)
			assert.NoError(t, confmap.Validate(cfg))
		})
	}
}

func TestConfig_OnQueueFull(t *testing.T) {
	tests := []struct {
		name     string
		defaults func(*Config)
		conf     map[string]any
		want     QueueFullAction
	}{
		{name: "default", want: QueueFullActionReject},
		{name: "reject", conf: map[string]any{"on_queue_full": "reject"}, want: QueueFullActionReject},
		{name: "block", conf: map[string]any{"on_queue_full": "block"}, want: QueueFullActionBlock},
		{name: "drop", conf: map[string]any{"on_queue_full": "drop"}, want: QueueFullActionDrop},
		{name: "block_on_overflow", conf: map[string]any{"block_on_overflow": true}, want: QueueFullActionBlock},
		{
			name:     "overrides component default of block_on_overflow",
			defaults: func(cfg *Config) { cfg.BlockOnOverflow = true },
			conf:     map[string]any{"on_queue_full": "reject"},
			want:     QueueFullActionReject,
		},
		{
			name:     "block_on_overflow overrides component default of on_queue_full",
			defaults: func(cfg *Config) { cfg.OnQueueFull = QueueFullActionBlock },
			conf:     map[string]any{"block_on_overflow": false},
			want:     QueueFullActionReject,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newTestConfig()
			cfg.WaitForResult = false
			cfg.BlockOnOverflow = false
			if tt.defaults != nil {
				tt.defaults(&cfg)
			}
			require.NoError(t, confmap.NewFromStringMap(tt.conf).Unmarshal(&cfg))
			require.NoError(t, confmap.Validate(cfg))
			assert.Equal(t, tt.want, cfg.queueFullAction())
		})
	}
}

func TestConfig_OnQueueFull_Invalid(t *testing.T) {
	cfg := newTestConfig()
	require.ErrorContains(t, confmap.NewFromStringMap(map[string]any{
		"on_queue_full":     "drop",
		"block_on_overflow": false,
	}).Unmarshal(&cfg), "`on_queue_full` and `block_on_overflow` cannot be set together")

	cfg = newTestConfig()
	cfg.OnQueueFull = "ignore"
	require.EqualError(t, confmap.Validate(cfg), "on_queue_full: invalid value \"ignore\", must be one of `reject`, `block` or `drop`")

	cfg = newTestConfig()
	cfg.OnQueueFull = QueueFullActionDrop
	cfg.WaitForResult = true
	require.EqualError(t, confmap.Validate(cfg), "`wait_for_result` is not supported with `on_queue_full: drop`")
}
