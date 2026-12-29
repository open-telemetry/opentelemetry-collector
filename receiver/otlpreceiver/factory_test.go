// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otlpreceiver

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configgrpc"
	"go.opentelemetry.io/collector/config/confighttp"
	"go.opentelemetry.io/collector/config/configmiddleware"
	"go.opentelemetry.io/collector/config/confignet"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configtls"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/consumer/xconsumer"
	"go.opentelemetry.io/collector/extension/extensionmiddleware"
	"go.opentelemetry.io/collector/internal/telemetry"
	"go.opentelemetry.io/collector/internal/telemetry/telemetrytest"
	"go.opentelemetry.io/collector/internal/testutil"
	"go.opentelemetry.io/collector/receiver/otlpreceiver/internal/metadata"
	"go.opentelemetry.io/collector/receiver/receivertest"
	"go.opentelemetry.io/collector/receiver/xreceiver"
)

func TestFactoryCreateDefaultConfig(t *testing.T) {
	factory := NewFactory()
	cfg := factory.CreateDefaultConfig()
	assert.NotNil(t, cfg, "failed to create default config")
	assert.NoError(t, componenttest.CheckConfigStruct(cfg))
}

func TestCreateSameReceiver(t *testing.T) {
	factory := NewFactory()
	cfg := factory.CreateDefaultConfig().(*Config)
	cfg.Protocols.GRPC.GetOrInsertDefault().NetAddr.Endpoint = testutil.GetAvailableLocalAddress(t)
	cfg.Protocols.HTTP.GetOrInsertDefault().ServerConfig.NetAddr.Endpoint = testutil.GetAvailableLocalAddress(t)

	creationSet := receivertest.NewNopSettings(factory.Type())
	var droppedAttrs []string
	creationSet.Logger = telemetrytest.MockInjectorLogger(creationSet.Logger, &droppedAttrs)

	tReceiver, err := factory.CreateTraces(context.Background(), creationSet, cfg, consumertest.NewNop())
	assert.NotNil(t, tReceiver)
	require.NoError(t, err)

	mReceiver, err := factory.CreateMetrics(context.Background(), creationSet, cfg, consumertest.NewNop())
	assert.NotNil(t, mReceiver)
	require.NoError(t, err)

	lReceiver, err := factory.CreateMetrics(context.Background(), creationSet, cfg, consumertest.NewNop())
	assert.NotNil(t, lReceiver)
	require.NoError(t, err)

	pReceiver, err := factory.(xreceiver.Factory).CreateProfiles(context.Background(), creationSet, cfg, consumertest.NewNop())
	assert.NotNil(t, pReceiver)
	require.NoError(t, err)

	assert.Same(t, tReceiver, mReceiver)
	assert.Same(t, tReceiver, lReceiver)
	assert.Same(t, tReceiver, pReceiver)

	// Test that we've dropped the relevant injected attributes exactly once
	assert.ElementsMatch(t, droppedAttrs, []string{telemetry.SignalKey})
}

func TestCreateTraces(t *testing.T) {
	factory := NewFactory()
	defaultGRPCSettings := configoptional.Some(configgrpc.ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint:  testutil.GetAvailableLocalAddress(t),
			Transport: confignet.TransportTypeTCP,
		},
	})
	defaultServerConfig := confighttp.NewDefaultServerConfig()
	defaultServerConfig.NetAddr.Endpoint = testutil.GetAvailableLocalAddress(t)
	defaultHTTPSettings := configoptional.Some(HTTPConfig{
		ServerConfig:   defaultServerConfig,
		TracesURLPath:  defaultTracesURLPath,
		MetricsURLPath: defaultMetricsURLPath,
		LogsURLPath:    defaultLogsURLPath,
	})

	tests := []struct {
		name         string
		cfg          *Config
		wantStartErr bool
		wantErr      bool
		sink         consumer.Traces
	}{
		{
			name: "default",
			cfg: &Config{
				Protocols: Protocols{
					GRPC: defaultGRPCSettings,
					HTTP: defaultHTTPSettings,
				},
			},
			sink: consumertest.NewNop(),
		},
		{
			name: "invalid_grpc_port",
			cfg: &Config{
				Protocols: Protocols{
					GRPC: configoptional.Some(configgrpc.ServerConfig{
						NetAddr: confignet.AddrConfig{
							Endpoint:  "localhost:112233",
							Transport: confignet.TransportTypeTCP,
						},
					}),
					HTTP: defaultHTTPSettings,
				},
			},
			wantStartErr: true,
			sink:         consumertest.NewNop(),
		},
		{
			name: "invalid_http_port",
			cfg: &Config{
				Protocols: Protocols{
					GRPC: defaultGRPCSettings,
					HTTP: configoptional.Some(HTTPConfig{
						ServerConfig: confighttp.ServerConfig{
							NetAddr: confignet.AddrConfig{
								Endpoint:  "localhost:112233",
								Transport: confignet.TransportTypeTCP,
							},
						},
						TracesURLPath: defaultTracesURLPath,
					}),
				},
			},
			wantStartErr: true,
			sink:         consumertest.NewNop(),
		},
		{
			name: "no_http_or_grcp_config",
			cfg: &Config{
				Protocols: Protocols{},
			},
			sink: consumertest.NewNop(),
		},
	}
	creationSet := receivertest.NewNopSettings(metadata.Type)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			tr, err := factory.CreateTraces(ctx, creationSet, tt.cfg, tt.sink)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tt.wantStartErr {
				assert.Error(t, tr.Start(ctx, componenttest.NewNopHost()))
			} else {
				assert.NoError(t, tr.Start(ctx, componenttest.NewNopHost()))
				assert.NoError(t, tr.Shutdown(ctx))
			}
		})
	}
}

func TestCreateMetric(t *testing.T) {
	factory := NewFactory()
	defaultGRPCSettings := configoptional.Some(configgrpc.ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint:  "127.0.0.1:0",
			Transport: confignet.TransportTypeTCP,
		},
	})
	defaultServerConfig := confighttp.NewDefaultServerConfig()
	defaultServerConfig.NetAddr.Endpoint = "127.0.0.1:0"
	defaultHTTPSettings := configoptional.Some(HTTPConfig{
		ServerConfig:   defaultServerConfig,
		TracesURLPath:  defaultTracesURLPath,
		MetricsURLPath: defaultMetricsURLPath,
		LogsURLPath:    defaultLogsURLPath,
	})

	tests := []struct {
		name         string
		cfg          *Config
		wantStartErr bool
		wantErr      bool
		sink         consumer.Metrics
	}{
		{
			name: "default",
			cfg: &Config{
				Protocols: Protocols{
					GRPC: defaultGRPCSettings,
					HTTP: defaultHTTPSettings,
				},
			},
			sink: consumertest.NewNop(),
		},
		{
			name: "invalid_grpc_address",
			cfg: &Config{
				Protocols: Protocols{
					GRPC: configoptional.Some(configgrpc.ServerConfig{
						NetAddr: confignet.AddrConfig{
							Endpoint:  "327.0.0.1:1122",
							Transport: confignet.TransportTypeTCP,
						},
					}),
					HTTP: defaultHTTPSettings,
				},
			},
			wantStartErr: true,
			sink:         consumertest.NewNop(),
		},
		{
			name: "invalid_http_address",
			cfg: &Config{
				Protocols: Protocols{
					GRPC: defaultGRPCSettings,
					HTTP: configoptional.Some(HTTPConfig{
						ServerConfig: confighttp.ServerConfig{
							NetAddr: confignet.AddrConfig{
								Endpoint:  "327.0.0.1:1122",
								Transport: confignet.TransportTypeTCP,
							},
						},
						MetricsURLPath: defaultMetricsURLPath,
					}),
				},
			},
			wantStartErr: true,
			sink:         consumertest.NewNop(),
		},
		{
			name: "no_http_or_grcp_config",
			cfg: &Config{
				Protocols: Protocols{},
			},
			sink: consumertest.NewNop(),
		},
	}
	creationSet := receivertest.NewNopSettings(metadata.Type)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			mr, err := factory.CreateMetrics(ctx, creationSet, tt.cfg, tt.sink)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tt.wantStartErr {
				assert.Error(t, mr.Start(ctx, componenttest.NewNopHost()))
			} else {
				require.NoError(t, mr.Start(ctx, componenttest.NewNopHost()))
				assert.NoError(t, mr.Shutdown(ctx))
			}
		})
	}
}

func TestCreateLogs(t *testing.T) {
	factory := NewFactory()
	defaultGRPCSettings := configoptional.Some(configgrpc.ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint:  testutil.GetAvailableLocalAddress(t),
			Transport: confignet.TransportTypeTCP,
		},
	})
	defaultServerConfig := confighttp.NewDefaultServerConfig()
	defaultServerConfig.NetAddr.Endpoint = testutil.GetAvailableLocalAddress(t)
	defaultHTTPSettings := configoptional.Some(HTTPConfig{
		ServerConfig:   defaultServerConfig,
		TracesURLPath:  defaultTracesURLPath,
		MetricsURLPath: defaultMetricsURLPath,
		LogsURLPath:    defaultLogsURLPath,
	})

	tests := []struct {
		name         string
		cfg          *Config
		wantStartErr bool
		wantErr      bool
		sink         consumer.Logs
	}{
		{
			name: "default",
			cfg: &Config{
				Protocols: Protocols{
					GRPC: defaultGRPCSettings,
					HTTP: defaultHTTPSettings,
				},
			},
			sink: consumertest.NewNop(),
		},
		{
			name: "invalid_grpc_address",
			cfg: &Config{
				Protocols: Protocols{
					GRPC: configoptional.Some(configgrpc.ServerConfig{
						NetAddr: confignet.AddrConfig{
							Endpoint:  "327.0.0.1:1122",
							Transport: confignet.TransportTypeTCP,
						},
					}),
					HTTP: defaultHTTPSettings,
				},
			},
			wantStartErr: true,
			sink:         consumertest.NewNop(),
		},
		{
			name: "invalid_http_address",
			cfg: &Config{
				Protocols: Protocols{
					GRPC: defaultGRPCSettings,
					HTTP: configoptional.Some(HTTPConfig{
						ServerConfig: confighttp.ServerConfig{
							NetAddr: confignet.AddrConfig{
								Endpoint:  "327.0.0.1:1122",
								Transport: confignet.TransportTypeTCP,
							},
						},
						LogsURLPath: defaultLogsURLPath,
					}),
				},
			},
			wantStartErr: true,
			sink:         consumertest.NewNop(),
		},
		{
			name: "no_http_or_grcp_config",
			cfg: &Config{
				Protocols: Protocols{},
			},
			sink: consumertest.NewNop(),
		},
	}
	creationSet := receivertest.NewNopSettings(metadata.Type)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			mr, err := factory.CreateLogs(ctx, creationSet, tt.cfg, tt.sink)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tt.wantStartErr {
				assert.Error(t, mr.Start(ctx, componenttest.NewNopHost()))
			} else {
				require.NoError(t, mr.Start(ctx, componenttest.NewNopHost()))
				assert.NoError(t, mr.Shutdown(ctx))
			}
		})
	}
}

func TestCreateProfiles(t *testing.T) {
	factory := NewFactory()
	defaultGRPCSettings := configoptional.Some(configgrpc.ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint:  testutil.GetAvailableLocalAddress(t),
			Transport: confignet.TransportTypeTCP,
		},
	})
	defaultServerConfig := confighttp.NewDefaultServerConfig()
	defaultServerConfig.NetAddr.Endpoint = testutil.GetAvailableLocalAddress(t)
	defaultHTTPSettings := configoptional.Some(HTTPConfig{
		ServerConfig:   defaultServerConfig,
		TracesURLPath:  defaultTracesURLPath,
		MetricsURLPath: defaultMetricsURLPath,
		LogsURLPath:    defaultLogsURLPath,
	})

	tests := []struct {
		name         string
		cfg          *Config
		wantStartErr bool
		wantErr      bool
		sink         xconsumer.Profiles
	}{
		{
			name: "default",
			cfg: &Config{
				Protocols: Protocols{
					GRPC: defaultGRPCSettings,
					HTTP: defaultHTTPSettings,
				},
			},
			sink: consumertest.NewNop(),
		},
		{
			name: "invalid_grpc_port",
			cfg: &Config{
				Protocols: Protocols{
					GRPC: configoptional.Some(configgrpc.ServerConfig{
						NetAddr: confignet.AddrConfig{
							Endpoint:  "localhost:112233",
							Transport: confignet.TransportTypeTCP,
						},
					}),
					HTTP: defaultHTTPSettings,
				},
			},
			wantStartErr: true,
			sink:         consumertest.NewNop(),
		},
		{
			name: "invalid_http_port",
			cfg: &Config{
				Protocols: Protocols{
					GRPC: defaultGRPCSettings,
					HTTP: configoptional.Some(HTTPConfig{
						ServerConfig: confighttp.ServerConfig{
							NetAddr: confignet.AddrConfig{
								Endpoint:  "localhost:112233",
								Transport: confignet.TransportTypeTCP,
							},
						},
					}),
				},
			},
			wantStartErr: true,
			sink:         consumertest.NewNop(),
		},
		{
			name: "no_http_or_grcp_config",
			cfg: &Config{
				Protocols: Protocols{},
			},
			sink: consumertest.NewNop(),
		},
	}
	creationSet := receivertest.NewNopSettings(metadata.Type)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			tr, err := factory.(xreceiver.Factory).CreateProfiles(ctx, creationSet, tt.cfg, tt.sink)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tt.wantStartErr {
				assert.Error(t, tr.Start(ctx, componenttest.NewNopHost()))
			} else {
				assert.NoError(t, tr.Start(ctx, componenttest.NewNopHost()))
				assert.NoError(t, tr.Shutdown(ctx))
			}
		})
	}
}

var _ extensionmiddleware.HTTPServerProtocolConfig = h2cMiddlewareConfig{}

// h2cMiddlewareConfig is a middleware config that requests unencrypted HTTP/2.
type h2cMiddlewareConfig struct{}

func (h2cMiddlewareConfig) RequiredHTTPServerProtocols() http.Protocols {
	var p http.Protocols
	p.SetUnencryptedHTTP2(true)
	return p
}

func TestValidateWithExtensions(t *testing.T) {
	middlewareID := component.MustNewIDWithName("protocol", "proxy")
	resolveNone := func(component.ID) (component.Config, bool) { return nil, false }
	resolveWithoutProtocols := func(component.ID) (component.Config, bool) { return &struct{}{}, true }
	withMiddleware := func(cfg *Config) {
		cfg.Protocols.HTTP.GetOrInsertDefault().ServerConfig.Middlewares = []configmiddleware.Config{{ID: middlewareID}}
	}

	tests := []struct {
		name    string
		modify  func(*Config)
		resolve xreceiver.ResolveExtensionConfigFunc
		wantErr string
	}{
		{
			name:    "no_middlewares",
			resolve: resolveNone,
		},
		{
			name:    "unresolved_middleware",
			modify:  withMiddleware,
			resolve: resolveNone,
			wantErr: `protocols::http::middlewares::0::id: references middleware "protocol/proxy" which is not configured or not enabled in service::extensions`,
		},
		{
			name:    "resolved_middleware_without_protocols",
			modify:  withMiddleware,
			resolve: resolveWithoutProtocols,
		},
		{
			name: "h2c_middleware_with_tls",
			modify: func(cfg *Config) {
				withMiddleware(cfg)
				cfg.Protocols.HTTP.Get().ServerConfig.TLS = configoptional.Some(configtls.ServerConfig{})
			},
			resolve: func(component.ID) (component.Config, bool) { return h2cMiddlewareConfig{}, true },
			wantErr: `protocols::http::middlewares::0::id: middleware "protocol/proxy" requests unencrypted HTTP/2, but this listener requires TLS`,
		},
		{
			name: "http_disabled",
			modify: func(cfg *Config) {
				withMiddleware(cfg)
				cfg.Protocols.HTTP = configoptional.None[HTTPConfig]()
			},
			resolve: resolveNone,
		},
	}
	factory := NewFactory()
	validator := factory.(xreceiver.ExtensionsValidator)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := factory.CreateDefaultConfig().(*Config)
			if tt.modify != nil {
				tt.modify(cfg)
			}
			err := validator.ValidateWithExtensions(cfg, tt.resolve)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tt.wantErr)
		})
	}
}
