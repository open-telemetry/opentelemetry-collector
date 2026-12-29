// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otlphttpexporter

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/config/confighttp"
	"go.opentelemetry.io/collector/config/configopaque"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/config/configtls"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
)

func TestUnmarshalDefaultConfig(t *testing.T) {
	factory := NewFactory()
	cfg := factory.CreateDefaultConfig()
	require.NoError(t, confmap.New().Unmarshal(&cfg))
	assert.Equal(t, factory.CreateDefaultConfig(), cfg)
	// Default/Empty config is invalid.
	assert.Error(t, confmap.Validate(cfg))
}

func TestUnmarshalConfig(t *testing.T) {
	defaultMaxConnsPerHost := http.DefaultTransport.(*http.Transport).MaxConnsPerHost

	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config.yaml"))
	require.NoError(t, err)
	factory := NewFactory()
	cfg := factory.CreateDefaultConfig()
	require.NoError(t, cm.Unmarshal(&cfg))
	assert.Equal(t,
		&Config{
			RetryConfig: RetryConfig{
				BackOffConfig: configretry.BackOffConfig{
					Enabled:             true,
					InitialInterval:     10 * time.Second,
					RandomizationFactor: 0.7,
					Multiplier:          1.3,
					MaxInterval:         1 * time.Minute,
					MaxElapsedTime:      10 * time.Minute,
				},
				RetryableStatuses: []int{429, 503},
			},
			QueueConfig: configoptional.Some(exporterhelper.QueueBatchConfig{
				Sizer:        exporterhelper.RequestSizerTypeRequests,
				NumConsumers: 2,
				QueueSize:    10,
				Batch:        configoptional.Default(exporterhelper.NewDefaultBatchConfig()),
			}),
			Encoding: EncodingProto,
			ClientConfig: confighttp.ClientConfig{
				Headers: configopaque.MapList{
					{Name: "another", Value: "somevalue"},
					{Name: "can you have a . here?", Value: "F0000000-0000-0000-0000-000000000000"},
					{Name: "header1", Value: "234"},
				},
				Endpoint: "https://1.2.3.4:1234",
				Keepalive: configoptional.Some(confighttp.KeepaliveClientConfig{
					MaxIdleConns:    100,
					IdleConnTimeout: 90 * time.Second,
				}),
				TLS: configtls.ClientConfig{
					Config: configtls.Config{
						CAFile:   "/var/lib/mycert.pem",
						CertFile: "certfile",
						KeyFile:  "keyfile",
					},
					Insecure: true,
				},
				ReadBufferSize:    123,
				WriteBufferSize:   345,
				Timeout:           time.Second * 10,
				Compression:       "gzip",
				MaxConnsPerHost:   defaultMaxConnsPerHost,
				ForceAttemptHTTP2: true,
				ResponseBody: configoptional.Some(confighttp.ResponseBody{
					MaxSize: defaultMaxResponseBodySize,
				}),
			},
			ProfilesEndpoint: "https://custom.profiles.endpoint:8080/v1development/profiles",
		}, cfg)
}

func TestUnmarshalConfigInvalidEncoding(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "bad_invalid_encoding.yaml"))
	require.NoError(t, err)
	factory := NewFactory()
	cfg := factory.CreateDefaultConfig()
	assert.Error(t, cm.Unmarshal(&cfg))
}

func TestUnmarshalEncoding(t *testing.T) {
	tests := []struct {
		name          string
		encodingBytes []byte
		expected      EncodingType
		shouldError   bool
	}{
		{
			name:          "UnmarshalEncodingProto",
			encodingBytes: []byte("proto"),
			expected:      EncodingProto,
			shouldError:   false,
		},
		{
			name:          "UnmarshalEncodingJson",
			encodingBytes: []byte("json"),
			expected:      EncodingJSON,
			shouldError:   false,
		},
		{
			name:          "UnmarshalEmptyEncoding",
			encodingBytes: []byte(""),
			shouldError:   true,
		},
		{
			name:          "UnmarshalInvalidEncoding",
			encodingBytes: []byte("invalid"),
			shouldError:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var encoding EncodingType
			err := encoding.UnmarshalText(tt.encodingBytes)

			if tt.shouldError {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expected, encoding)
			}
		})
	}
}

func TestUnmarshalRetryableStatuses(t *testing.T) {
	tests := []struct {
		name     string
		confMap  map[string]any
		expected []int
	}{
		{
			name: "omitted retryable_statuses preserves default",
			confMap: map[string]any{
				"retry_on_failure": map[string]any{
					"enabled": true,
				},
			},
			expected: []int{429, 502, 503, 504},
		},
		{
			name: "configured retryable_statuses",
			confMap: map[string]any{
				"retry_on_failure": map[string]any{
					"retryable_statuses": []any{429, 502, 503, 504, 530},
				},
			},
			expected: []int{429, 502, 503, 504, 530},
		},
		{
			name: "explicitly empty list unmarshals to non-nil empty slice",
			confMap: map[string]any{
				"retry_on_failure": map[string]any{
					"retryable_statuses": []any{},
				},
			},
			expected: []int{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			factory := NewFactory()
			cfg := factory.CreateDefaultConfig()
			cm := confmap.NewFromStringMap(tt.confMap)
			require.NoError(t, cm.Unmarshal(&cfg))
			oCfg := cfg.(*Config)
			assert.Equal(t, tt.expected, oCfg.RetryConfig.RetryableStatuses)
			if len(tt.expected) == 0 {
				assert.NotNil(t, oCfg.RetryConfig.RetryableStatuses)
			}
		})
	}
}

func TestConfigValidate(t *testing.T) {
	tests := []struct {
		name        string
		cfg         *Config
		wantErr     bool
		expectedErr string
	}{
		{
			name: "no endpoints specified",
			cfg: &Config{
				ClientConfig: confighttp.ClientConfig{},
			},
			wantErr:     true,
			expectedErr: "at least one endpoint must be specified",
		},
		{
			name: "main endpoint specified",
			cfg: &Config{
				ClientConfig: confighttp.ClientConfig{
					Endpoint: "http://localhost:4318",
				},
			},
			wantErr: false,
		},
		{
			name: "only traces endpoint specified",
			cfg: &Config{
				ClientConfig:   confighttp.ClientConfig{},
				TracesEndpoint: "http://localhost:4318/v1/traces",
			},
			wantErr: false,
		},
		{
			name: "only profiles endpoint specified",
			cfg: &Config{
				ClientConfig:     confighttp.ClientConfig{},
				ProfilesEndpoint: "http://localhost:4318/v1development/profiles",
			},
			wantErr: false,
		},
		{
			name: "multiple endpoints specified",
			cfg: &Config{
				ClientConfig:     confighttp.ClientConfig{},
				TracesEndpoint:   "http://localhost:4318/v1/traces",
				MetricsEndpoint:  "http://localhost:4318/v1/metrics",
				LogsEndpoint:     "http://localhost:4318/v1/logs",
				ProfilesEndpoint: "http://localhost:4318/v1development/profiles",
			},
			wantErr: false,
		},
		{
			name: "valid retryable_statuses boundary 100",
			cfg: &Config{
				ClientConfig: confighttp.ClientConfig{Endpoint: "http://localhost:4318"},
				RetryConfig: RetryConfig{
					RetryableStatuses: []int{100},
				},
			},
			wantErr: false,
		},
		{
			name: "valid retryable_statuses boundary 599",
			cfg: &Config{
				ClientConfig: confighttp.ClientConfig{Endpoint: "http://localhost:4318"},
				RetryConfig: RetryConfig{
					RetryableStatuses: []int{599},
				},
			},
			wantErr: false,
		},
		{
			name: "valid retryable_statuses 530",
			cfg: &Config{
				ClientConfig: confighttp.ClientConfig{Endpoint: "http://localhost:4318"},
				RetryConfig: RetryConfig{
					RetryableStatuses: []int{530},
				},
			},
			wantErr: false,
		},
		{
			name: "valid retryable_statuses empty slice",
			cfg: &Config{
				ClientConfig: confighttp.ClientConfig{Endpoint: "http://localhost:4318"},
				RetryConfig: RetryConfig{
					RetryableStatuses: []int{},
				},
			},
			wantErr: false,
		},
		{
			name: "valid retryable_statuses nil slice",
			cfg: &Config{
				ClientConfig: confighttp.ClientConfig{Endpoint: "http://localhost:4318"},
				RetryConfig: RetryConfig{
					RetryableStatuses: nil,
				},
			},
			wantErr: false,
		},
		{
			name: "invalid retryable_statuses 99",
			cfg: &Config{
				ClientConfig: confighttp.ClientConfig{Endpoint: "http://localhost:4318"},
				RetryConfig: RetryConfig{
					RetryableStatuses: []int{99},
				},
			},
			wantErr:     true,
			expectedErr: "invalid HTTP status code in retry_on_failure.retryable_statuses: 99 (must be in range 100-599)",
		},
		{
			name: "invalid retryable_statuses 0",
			cfg: &Config{
				ClientConfig: confighttp.ClientConfig{Endpoint: "http://localhost:4318"},
				RetryConfig: RetryConfig{
					RetryableStatuses: []int{0},
				},
			},
			wantErr:     true,
			expectedErr: "invalid HTTP status code in retry_on_failure.retryable_statuses: 0 (must be in range 100-599)",
		},
		{
			name: "invalid retryable_statuses -1",
			cfg: &Config{
				ClientConfig: confighttp.ClientConfig{Endpoint: "http://localhost:4318"},
				RetryConfig: RetryConfig{
					RetryableStatuses: []int{-1},
				},
			},
			wantErr:     true,
			expectedErr: "invalid HTTP status code in retry_on_failure.retryable_statuses: -1 (must be in range 100-599)",
		},
		{
			name: "invalid retryable_statuses 600",
			cfg: &Config{
				ClientConfig: confighttp.ClientConfig{Endpoint: "http://localhost:4318"},
				RetryConfig: RetryConfig{
					RetryableStatuses: []int{600},
				},
			},
			wantErr:     true,
			expectedErr: "invalid HTTP status code in retry_on_failure.retryable_statuses: 600 (must be in range 100-599)",
		},
		{
			name: "invalid retryable_statuses mixed with invalid",
			cfg: &Config{
				ClientConfig: confighttp.ClientConfig{Endpoint: "http://localhost:4318"},
				RetryConfig: RetryConfig{
					RetryableStatuses: []int{429, 99, 503},
				},
			},
			wantErr:     true,
			expectedErr: "invalid HTTP status code in retry_on_failure.retryable_statuses: 99 (must be in range 100-599)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.expectedErr)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
