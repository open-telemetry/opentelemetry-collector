// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package configgrpc

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/balancer"
	"google.golang.org/grpc/balancer/pickfirst"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/resolver"
	"google.golang.org/grpc/resolver/manual"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"go.opentelemetry.io/collector/client"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configauth"
	"go.opentelemetry.io/collector/config/configcompression"
	"go.opentelemetry.io/collector/config/configgrpc/internal/grpccompression/zstd"
	"go.opentelemetry.io/collector/config/confignet"
	"go.opentelemetry.io/collector/config/configopaque"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configtls"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/extension"
	"go.opentelemetry.io/collector/extension/extensionauth"
	"go.opentelemetry.io/collector/extension/extensionauth/extensionauthtest"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/pmetric/pmetricotlp"
	"go.opentelemetry.io/collector/pdata/pprofile"
	"go.opentelemetry.io/collector/pdata/pprofile/pprofileotlp"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pdata/ptrace/ptraceotlp"
)

var (
	_ extension.Extension  = (*mockAuthServer)(nil)
	_ extensionauth.Server = (*mockAuthServer)(nil)
)

type mockAuthServer struct {
	component.StartFunc
	component.ShutdownFunc
	extensionauth.ServerAuthenticateFunc
}

func newMockAuthServer(auth func(ctx context.Context, sources map[string][]string) (context.Context, error)) extensionauth.Server {
	return &mockAuthServer{ServerAuthenticateFunc: auth}
}

func TestNewDefaultKeepaliveClientConfig(t *testing.T) {
	expectedKeepaliveClientConfig := KeepaliveClientConfig{
		Time:    time.Second * 10,
		Timeout: time.Second * 10,
	}
	keepaliveClientConfig := NewDefaultKeepaliveClientConfig()
	assert.Equal(t, expectedKeepaliveClientConfig, keepaliveClientConfig)
}

func TestNewDefaultClientConfig(t *testing.T) {
	keepalive := NewDefaultKeepaliveClientConfig()
	expected := ClientConfig{
		TLS:          configtls.NewDefaultClientConfig(),
		Keepalive:    configoptional.Some(keepalive),
		BalancerName: DefaultBalancerName,
	}

	result := NewDefaultClientConfig()

	assert.Equal(t, expected, result)
}

func TestNewDefaultKeepaliveServerParameters(t *testing.T) {
	expectedParams := KeepaliveServerParameters{}
	params := NewDefaultKeepaliveServerParameters()

	assert.Equal(t, expectedParams, params)
}

func TestNewDefaultKeepaliveEnforcementPolicy(t *testing.T) {
	expectedPolicy := KeepaliveEnforcementPolicy{}

	policy := NewDefaultKeepaliveEnforcementPolicy()

	assert.Equal(t, expectedPolicy, policy)
}

func TestNewDefaultKeepaliveServerConfig(t *testing.T) {
	expected := KeepaliveServerConfig{
		ServerParameters:  configoptional.Some(NewDefaultKeepaliveServerParameters()),
		EnforcementPolicy: configoptional.Some(NewDefaultKeepaliveEnforcementPolicy()),
	}
	result := NewDefaultKeepaliveServerConfig()
	assert.Equal(t, expected, result)
}

func TestNewDefaultServerConfig(t *testing.T) {
	expected := ServerConfig{
		Keepalive: configoptional.Some(NewDefaultKeepaliveServerConfig()),
		NetAddr: confignet.AddrConfig{
			Transport: confignet.TransportTypeTCP,
		},
	}

	result := NewDefaultServerConfig()

	assert.Equal(t, expected, result)
}

var (
	testAuthID    = component.MustNewID("testauth")
	mockID        = component.MustNewID("mock")
	doesntExistID = component.MustNewID("doesntexist")
)

func TestDefaultGrpcClientSettings(t *testing.T) {
	cc := &ClientConfig{
		TLS: configtls.ClientConfig{
			Insecure: true,
		},
	}
	opts, err := cc.getGrpcDialOptions(context.Background(), nil, componenttest.NewNopTelemetrySettings(), []ToClientConnOption{})
	require.NoError(t, err)
	/* Expecting 3 DialOptions:
	 * - WithDefaultCallOptions (WaitForReady)
	 * - WithTransportCredentials (TLS)
	 * - WithStatsHandler (always, for self-telemetry)
	 */
	assert.Len(t, opts, 3)
}

func TestGrpcClientExtraOption(t *testing.T) {
	cc := &ClientConfig{
		TLS: configtls.ClientConfig{
			Insecure: true,
		},
	}
	extraOpt := grpc.WithUserAgent("test-agent")
	opts, err := cc.getGrpcDialOptions(
		context.Background(),
		nil,
		componenttest.NewNopTelemetrySettings(),
		[]ToClientConnOption{WithGrpcDialOption(extraOpt)},
	)
	require.NoError(t, err)
	/* Expecting 3 DialOptions:
	 * - WithDefaultCallOptions (WaitForReady)
	 * - WithTransportCredentials (TLS)
	 * - WithStatsHandler (always, for self-telemetry)
	 * - extraOpt
	 */
	assert.Len(t, opts, 4)
	assert.Equal(t, opts[3], extraOpt)
}

func TestAllGrpcClientSettings(t *testing.T) {
	tests := []struct {
		settings   ClientConfig
		name       string
		extensions map[component.ID]component.Component
	}{
		{
			name: "test all with gzip compression",
			settings: ClientConfig{
				Headers: configopaque.MapList{
					{Name: "test", Value: "test"},
				},
				Endpoint:    "localhost:1234",
				Compression: configcompression.TypeGzip,
				TLS: configtls.ClientConfig{
					Insecure: false,
				},
				Keepalive: configoptional.Some(KeepaliveClientConfig{
					Time:                time.Second,
					Timeout:             time.Second,
					PermitWithoutStream: true,
				}),
				ReadBufferSize:  1024,
				WriteBufferSize: 1024,
				WaitForReady:    true,
				BalancerName:    "round_robin",
				Authority:       "pseudo-authority",
				Auth:            configoptional.Some(configauth.Config{AuthenticatorID: testAuthID}),
			},
			extensions: map[component.ID]component.Component{
				testAuthID: extensionauthtest.NewNopClient(),
			},
		},
		{
			name: "test all with snappy compression",
			settings: ClientConfig{
				Headers: configopaque.MapList{
					{Name: "test", Value: "test"},
				},
				Endpoint:    "localhost:1234",
				Compression: configcompression.TypeSnappy,
				TLS: configtls.ClientConfig{
					Insecure: false,
				},
				Keepalive: configoptional.Some(KeepaliveClientConfig{
					Time:                time.Second,
					Timeout:             time.Second,
					PermitWithoutStream: true,
				}),
				ReadBufferSize:  1024,
				WriteBufferSize: 1024,
				WaitForReady:    true,
				BalancerName:    "round_robin",
				Authority:       "pseudo-authority",
				Auth:            configoptional.Some(configauth.Config{AuthenticatorID: testAuthID}),
			},
			extensions: map[component.ID]component.Component{
				testAuthID: extensionauthtest.NewNopClient(),
			},
		},
		{
			name: "test all with zstd compression",
			settings: ClientConfig{
				Headers: configopaque.MapList{
					{Name: "test", Value: "test"},
				},
				Endpoint:    "localhost:1234",
				Compression: configcompression.TypeZstd,
				TLS: configtls.ClientConfig{
					Insecure: false,
				},
				Keepalive: configoptional.Some(KeepaliveClientConfig{
					Time:                time.Second,
					Timeout:             time.Second,
					PermitWithoutStream: true,
				}),
				ReadBufferSize:  1024,
				WriteBufferSize: 1024,
				WaitForReady:    true,
				BalancerName:    "round_robin",
				Authority:       "pseudo-authority",
				Auth:            configoptional.Some(configauth.Config{AuthenticatorID: testAuthID}),
			},
			extensions: map[component.ID]component.Component{
				testAuthID: extensionauthtest.NewNopClient(),
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			opts, err := test.settings.getGrpcDialOptions(context.Background(), test.extensions, componenttest.NewNopTelemetrySettings(), []ToClientConnOption{})
			require.NoError(t, err)
			/* Expecting 11 DialOptions:
			 * - WithDefaultCallOptions (Compression)
			 * - WithTransportCredentials (TLS)
			 * - WithDefaultServiceConfig (BalancerName)
			 * - WithAuthority (Authority)
			 * - WithStatsHandler (always, for self-telemetry)
			 * - WithReadBufferSize (ReadBufferSize)
			 * - WithWriteBufferSize (WriteBufferSize)
			 * - WithKeepaliveParams (Keepalive)
			 * - WithPerRPCCredentials (Auth)
			 * - WithUnaryInterceptor/WithStreamInterceptor (Headers)
			 */
			assert.Len(t, opts, 11)
		})
	}
}

func TestSanitizeEndpoint(t *testing.T) {
	cfg := NewDefaultClientConfig()
	cfg.Endpoint = "dns://authority/backend.example.com:4317"
	assert.Equal(t, "backend.example.com:4317", cfg.sanitizedEndpoint())
	cfg.Endpoint = "dns:///backend.example.com:4317"
	assert.Equal(t, "backend.example.com:4317", cfg.sanitizedEndpoint())
	cfg.Endpoint = "dns:////backend.example.com:4317"
	assert.Equal(t, "/backend.example.com:4317", cfg.sanitizedEndpoint())
	cfg.Endpoint = "passthrough:///backend.example.com:4317"
	assert.Equal(t, "backend.example.com:4317", cfg.sanitizedEndpoint())
	cfg.Endpoint = "xds:///my-service:4317"
	assert.Equal(t, "my-service:4317", cfg.sanitizedEndpoint())
	// Unparseable URI with :// falls back to returning the endpoint as-is.
	cfg.Endpoint = "bad\x7f://host:4317"
	assert.Equal(t, "bad\x7f://host:4317", cfg.sanitizedEndpoint())
}

func TestDefaultServiceConfig(t *testing.T) {
	tests := []struct {
		name         string
		balancerName string
		pickFirst    configoptional.Optional[PickFirstConfig]
		rotate       bool
		validateCfg  bool
		expected     string
	}{
		{
			name:         "round_robin",
			balancerName: DefaultBalancerName,
			validateCfg:  true,
			expected:     `{"loadBalancingPolicy":"round_robin"}`,
		},
		{
			name:         "pick_first without the pick_first block keeps address order",
			balancerName: pickfirst.Name,
			validateCfg:  true,
			expected:     `{"loadBalancingPolicy":"pick_first"}`,
		},
		{
			name:         "pick_first shuffles addresses",
			balancerName: pickfirst.Name,
			pickFirst:    configoptional.Some(PickFirstConfig{ShuffleAddressList: true}),
			validateCfg:  true,
			expected:     `{"loadBalancingConfig":[{"pick_first":{"shuffleAddressList":true}}]}`,
		},
		{
			name:         "pick_first with shuffle_address_list false",
			balancerName: pickfirst.Name,
			pickFirst:    configoptional.Some(PickFirstConfig{}),
			validateCfg:  true,
			expected:     `{"loadBalancingConfig":[{"pick_first":{"shuffleAddressList":false}}]}`,
		},
		{
			name:         "empty balancer_name uses pick_first",
			balancerName: "",
			pickFirst:    configoptional.Some(PickFirstConfig{ShuffleAddressList: true}),
			validateCfg:  true,
			expected:     `{"loadBalancingConfig":[{"pick_first":{"shuffleAddressList":true}}]}`,
		},
		{
			name:         "empty balancer_name without pick_first and rotation disabled",
			balancerName: "",
			validateCfg:  true,
			expected:     `{"loadBalancingPolicy":""}`,
		},
		{
			name:         "custom balancer with rotation disabled",
			balancerName: "custom_policy",
			expected:     `{"loadBalancingPolicy":"custom_policy"}`,
		},
		{
			name:         "rotation enabled for round_robin",
			balancerName: DefaultBalancerName,
			rotate:       true,
			validateCfg:  true,
			expected:     `{"loadBalancingPolicy":"otel_certificate_round_robin"}`,
		},
		{
			name:         "rotation enabled for pick_first",
			balancerName: pickfirst.Name,
			rotate:       true,
			validateCfg:  true,
			expected:     `{"loadBalancingPolicy":"otel_certificate_pick_first"}`,
		},
		{
			name:         "rotation enabled for empty balancer_name resolves to pick_first",
			balancerName: "",
			rotate:       true,
			validateCfg:  true,
			expected:     `{"loadBalancingPolicy":"otel_certificate_pick_first"}`,
		},
		{
			name:         "rotation enabled for pick_first with shuffle_address_list true",
			balancerName: pickfirst.Name,
			pickFirst:    configoptional.Some(PickFirstConfig{ShuffleAddressList: true}),
			rotate:       true,
			validateCfg:  true,
			expected:     `{"loadBalancingConfig":[{"otel_certificate_pick_first":{"shuffleAddressList":true}}]}`,
		},
		{
			name:         "rotation enabled for pick_first with shuffle_address_list false",
			balancerName: pickfirst.Name,
			pickFirst:    configoptional.Some(PickFirstConfig{}),
			rotate:       true,
			validateCfg:  true,
			expected:     `{"loadBalancingConfig":[{"otel_certificate_pick_first":{"shuffleAddressList":false}}]}`,
		},
		{
			name:         "rotation enabled for empty balancer_name with pick_first block",
			balancerName: "",
			pickFirst:    configoptional.Some(PickFirstConfig{ShuffleAddressList: true}),
			rotate:       true,
			validateCfg:  true,
			expected:     `{"loadBalancingConfig":[{"otel_certificate_pick_first":{"shuffleAddressList":true}}]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := NewDefaultClientConfig()
			cfg.Endpoint = "localhost:4317"
			cfg.BalancerName = tt.balancerName
			cfg.PickFirst = tt.pickFirst

			got := cfg.defaultServiceConfig(tt.rotate)
			assert.True(t, json.Valid([]byte(got)))
			assert.Equal(t, tt.expected, got)

			if !tt.validateCfg {
				return
			}
			require.NoError(t, cfg.Validate())

			// grpc.NewClient rejects a service config that the balancer cannot parse.
			if tt.rotate {
				conn, err := grpc.NewClient(
					cfg.grpcDialTarget(),
					grpc.WithTransportCredentials(insecure.NewCredentials()),
					grpc.WithDefaultServiceConfig(got),
				)
				require.NoError(t, err)
				require.NoError(t, conn.Close())
				return
			}
			conn, err := cfg.ToClientConn(t.Context(), nil, componenttest.NewNopTelemetrySettings())
			require.NoError(t, err)
			require.NoError(t, conn.Close())
		})
	}
}

type inspectCredsBalancerBuilder struct {
	name    string
	onBuild func(balancer.BuildOptions)
}

func (b *inspectCredsBalancerBuilder) Name() string { return b.name }

func (b *inspectCredsBalancerBuilder) Build(cc balancer.ClientConn, opts balancer.BuildOptions) balancer.Balancer {
	if b.onBuild != nil {
		b.onBuild(opts)
	}
	return balancer.Get(pickfirst.Name).Build(cc, opts)
}

var (
	registerCustomBalancersOnce sync.Once
	customBalancerBuilds        atomic.Int32
	customBalancerSawRotation   atomic.Bool
)

func ensureCustomNoRotationBalancer() {
	registerCustomBalancersOnce.Do(func() {
		balancer.Register(&inspectCredsBalancerBuilder{
			name: "custom_no_rotation_balancer",
			onBuild: func(opts balancer.BuildOptions) {
				customBalancerBuilds.Add(1)
				if _, ok := opts.DialCreds.(*rotationCredentials); ok {
					customBalancerSawRotation.Store(true)
				}
			},
		})
	})
}

func TestClientCertificateRotationEligibility(t *testing.T) {
	dummyLoader := func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
		return &tls.Certificate{}, nil
	}
	tlsWithCert := &tls.Config{GetClientCertificate: dummyLoader}
	tlsWithoutCert := &tls.Config{}

	t.Run("supportsCertificateRotation", func(t *testing.T) {
		for _, tc := range []struct {
			balancerName string
			supported    bool
		}{
			{balancerName: "", supported: true},
			{balancerName: pickfirst.Name, supported: true},
			{balancerName: DefaultBalancerName, supported: true},
			{balancerName: "custom_no_rotation_balancer", supported: false},
		} {
			cfg := NewDefaultClientConfig()
			cfg.BalancerName = tc.balancerName
			assert.Equal(t, tc.supported, cfg.supportsCertificateRotation(), tc.balancerName)
		}
	})

	t.Run("rotatesClientCertificates", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			mutate   func(*ClientConfig)
			tlsCfg   *tls.Config
			expected bool
		}{
			{
				name:     "tls disabled",
				mutate:   func(cfg *ClientConfig) { cfg.TLS.Insecure = true },
				tlsCfg:   nil,
				expected: false,
			},
			{
				name:     "zero reload interval",
				mutate:   func(cfg *ClientConfig) { cfg.TLS.ReloadInterval = 0 },
				tlsCfg:   tlsWithCert,
				expected: false,
			},
			{
				name:     "negative reload interval",
				mutate:   func(cfg *ClientConfig) { cfg.TLS.ReloadInterval = -time.Second },
				tlsCfg:   tlsWithCert,
				expected: false,
			},
			{
				name: "no client certificate files",
				mutate: func(cfg *ClientConfig) {
					cfg.TLS.CertFile = ""
					cfg.TLS.KeyFile = ""
					cfg.TLS.CertPem = "pem"
					cfg.TLS.KeyPem = "key"
				},
				tlsCfg:   tlsWithCert,
				expected: false,
			},
			{
				name:     "nil GetClientCertificate",
				mutate:   func(*ClientConfig) {},
				tlsCfg:   tlsWithoutCert,
				expected: false,
			},
			{
				name:     "key file only with empty balancer name",
				mutate:   func(cfg *ClientConfig) { cfg.TLS.CertFile = ""; cfg.BalancerName = "" },
				tlsCfg:   tlsWithCert,
				expected: true,
			},
			{
				name:     "pick_first eligible",
				mutate:   func(cfg *ClientConfig) { cfg.BalancerName = pickfirst.Name },
				tlsCfg:   tlsWithCert,
				expected: true,
			},
			{
				name:     "default balancer eligible",
				mutate:   func(cfg *ClientConfig) { cfg.BalancerName = DefaultBalancerName },
				tlsCfg:   tlsWithCert,
				expected: true,
			},
			{
				name:     "unsupported balancer ineligible",
				mutate:   func(cfg *ClientConfig) { cfg.BalancerName = "custom_no_rotation_balancer" },
				tlsCfg:   tlsWithCert,
				expected: false,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cfg := NewDefaultClientConfig()
				cfg.TLS.CertFile = "testdata/client.crt"
				cfg.TLS.KeyFile = "testdata/client.key"
				cfg.TLS.ReloadInterval = time.Minute
				tc.mutate(&cfg)
				assert.Equal(t, tc.expected, cfg.rotatesClientCertificates(tc.tlsCfg))
			})
		}
	})

	t.Run("unsupported balancer does not receive rotation credentials", func(t *testing.T) {
		ensureCustomNoRotationBalancer()
		customBalancerBuilds.Store(0)
		customBalancerSawRotation.Store(false)

		cfg := NewDefaultClientConfig()
		cfg.Endpoint = "dns:///127.0.0.1:4317"
		cfg.BalancerName = "custom_no_rotation_balancer"
		cfg.TLS.CertFile = "testdata/client.crt"
		cfg.TLS.KeyFile = "testdata/client.key"
		cfg.TLS.ReloadInterval = time.Minute
		require.NoError(t, cfg.Validate())

		builder := manual.NewBuilderWithScheme("dns")
		builder.InitialState(resolver.State{Addresses: []resolver.Address{{Addr: "127.0.0.1:4317"}}})
		conn, err := cfg.ToClientConn(t.Context(), nil, componenttest.NewNopTelemetrySettings(),
			WithGrpcDialOption(grpc.WithResolvers(builder)))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, conn.Close()) })

		require.Eventually(t, func() bool {
			return customBalancerBuilds.Load() > 0
		}, 5*time.Second, 10*time.Millisecond)
		assert.False(t, customBalancerSawRotation.Load())
	})

	t.Run("caller service config overrides rotation policy", func(t *testing.T) {
		ensureCustomNoRotationBalancer()
		customBalancerBuilds.Store(0)
		customBalancerSawRotation.Store(false)

		cfg := NewDefaultClientConfig()
		cfg.Endpoint = "dns:///127.0.0.1:4317"
		cfg.BalancerName = DefaultBalancerName
		cfg.TLS.CertFile = "testdata/client.crt"
		cfg.TLS.KeyFile = "testdata/client.key"
		cfg.TLS.ReloadInterval = time.Minute
		require.NoError(t, cfg.Validate())

		builder := manual.NewBuilderWithScheme("dns")
		builder.InitialState(resolver.State{Addresses: []resolver.Address{{Addr: "127.0.0.1:4317"}}})
		conn, err := cfg.ToClientConn(t.Context(), nil, componenttest.NewNopTelemetrySettings(),
			WithGrpcDialOption(grpc.WithResolvers(builder)),
			WithGrpcDialOption(grpc.WithDefaultServiceConfig(`{"loadBalancingPolicy":"custom_no_rotation_balancer"}`)))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, conn.Close()) })

		require.Eventually(t, func() bool {
			return customBalancerBuilds.Load() > 0
		}, 5*time.Second, 10*time.Millisecond)
		assert.True(t, customBalancerSawRotation.Load())
	})
}

func TestUnmarshalPickFirst(t *testing.T) {
	cm := confmap.NewFromStringMap(map[string]any{
		"endpoint":      "localhost:4317",
		"balancer_name": "pick_first",
		"pick_first": map[string]any{
			"shuffle_address_list": true,
		},
	})
	cfg := NewDefaultClientConfig()
	require.NoError(t, cm.Unmarshal(&cfg))
	require.NoError(t, cfg.Validate())
	require.True(t, cfg.PickFirst.HasValue())
	assert.True(t, cfg.PickFirst.Get().ShuffleAddressList)
}

func TestValidatePickFirstRequiresPickFirstBalancer(t *testing.T) {
	cfg := NewDefaultClientConfig()
	cfg.Endpoint = "localhost:4317"
	cfg.PickFirst = configoptional.Some(PickFirstConfig{ShuffleAddressList: true})
	assert.ErrorContains(t, cfg.Validate(), `pick_first can only be set when balancer_name is pick_first or empty, got "round_robin"`)
}

func TestGrpcDialTarget(t *testing.T) {
	tests := []struct {
		name     string
		endpoint string
		expected string
	}{
		{
			name:     "bare endpoint passed as-is",
			endpoint: "backend.example.com:4317",
			expected: "backend.example.com:4317",
		},
		{
			name:     "http prefix is stripped",
			endpoint: "http://backend.example.com:4317",
			expected: "backend.example.com:4317",
		},
		{
			name:     "https prefix is stripped",
			endpoint: "https://backend.example.com:4317",
			expected: "backend.example.com:4317",
		},
		{
			name:     "dns scheme is preserved for grpc",
			endpoint: "dns:///backend.example.com:4317",
			expected: "dns:///backend.example.com:4317",
		},
		{
			name:     "passthrough scheme is preserved for grpc",
			endpoint: "passthrough:///backend.example.com:4317",
			expected: "passthrough:///backend.example.com:4317",
		},
		{
			name:     "xds scheme is preserved for grpc",
			endpoint: "xds:///my-service:4317",
			expected: "xds:///my-service:4317",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := NewDefaultClientConfig()
			cfg.Endpoint = tt.endpoint
			assert.Equal(t, tt.expected, cfg.grpcDialTarget())
		})
	}
}

func TestValidateEndpoint(t *testing.T) {
	cfg := NewDefaultClientConfig()
	cfg.Endpoint = "dns://authority/backend.example.com:4317"
	assert.NoError(t, cfg.Validate())
	cfg.Endpoint = "unix:///my/unix/socket.sock"
	assert.NoError(t, cfg.Validate())
}

func TestValidateGrpcSchemeEndpoint(t *testing.T) {
	cfg := NewDefaultClientConfig()
	cfg.Endpoint = "passthrough:///backend.example.com:4317"
	assert.NoError(t, cfg.Validate())
	cfg.Endpoint = "dns:///backend.example.com:4317"
	assert.NoError(t, cfg.Validate())
}

func TestClientCertificateReloadPreservesResolver(t *testing.T) {
	cfg := NewDefaultClientConfig()
	cfg.Endpoint = "dns:///127.0.0.1:4317"
	cfg.TLS.CertFile = "testdata/client.crt"
	cfg.TLS.KeyFile = "testdata/client.key"
	cfg.TLS.ReloadInterval = time.Minute

	builder := manual.NewBuilderWithScheme("dns")
	var selected atomic.Bool
	builder.BuildCallback = func(resolver.Target, resolver.ClientConn, resolver.BuildOptions) {
		selected.Store(true)
	}
	conn, err := cfg.ToClientConn(t.Context(), nil, componenttest.NewNopTelemetrySettings(),
		WithGrpcDialOption(grpc.WithResolvers(builder)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	require.True(t, selected.Load(), "the caller's DNS resolver should be selected")
}

func TestToClientConnWithPassthroughEndpoint(t *testing.T) {
	cfg := ClientConfig{
		Endpoint: "passthrough:///localhost:1234",
		TLS: configtls.ClientConfig{
			Insecure: true,
		},
	}
	conn, err := cfg.ToClientConn(context.Background(), nil, componenttest.NewNopTelemetrySettings())
	require.NoError(t, err)
	require.NotNil(t, conn)
	assert.NoError(t, conn.Close())
}

func TestHeaders(t *testing.T) {
	traceServer := &grpcTraceServer{}
	server, addr := traceServer.startTestServer(t, configoptional.Some(ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint:  "localhost:0",
			Transport: confignet.TransportTypeTCP,
		},
	}))
	defer server.Stop()

	// Create client and send request to server with headers
	resp, errResp := sendTestRequest(t, ClientConfig{
		Endpoint: addr,
		TLS: configtls.ClientConfig{
			Insecure: true,
		},
		Headers: configopaque.MapList{
			{Name: "testheader", Value: "testvalue"},
		},
	})
	require.NoError(t, errResp)
	assert.NotNil(t, resp)

	// Check received headers
	md, ok := metadata.FromIncomingContext(traceServer.recordedContext)
	require.True(t, ok)
	assert.Equal(t, []string{"testvalue"}, md.Get("testheader"))
}

func TestDefaultGrpcServerSettings(t *testing.T) {
	gss := &ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint: "0.0.0.0:1234",
		},
	}
	opts, err := gss.getGrpcServerOptions(context.Background(), nil, componenttest.NewNopTelemetrySettings(), []ToServerOption{}, nil)
	require.NoError(t, err)
	assert.Len(t, opts, 3)
}

func TestGrpcServerExtraOption(t *testing.T) {
	gss := &ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint: "0.0.0.0:1234",
		},
	}
	extraOpt := grpc.ConnectionTimeout(1_000_000_000)
	opts, err := gss.getGrpcServerOptions(
		context.Background(),
		nil,
		componenttest.NewNopTelemetrySettings(),
		[]ToServerOption{WithGrpcServerOption(extraOpt)},
		nil,
	)
	require.NoError(t, err)
	assert.Len(t, opts, 4)
	assert.Equal(t, opts[3], extraOpt)
}

func TestGrpcServerValidate(t *testing.T) {
	tests := []struct {
		gss *ServerConfig
		err string
	}{
		{
			gss: &ServerConfig{
				MaxRecvMsgSizeMiB: -1,
				NetAddr: confignet.AddrConfig{
					Endpoint: "0.0.0.0:1234",
				},
			},
			err: "invalid max_recv_msg_size_mib value",
		},
		{
			gss: &ServerConfig{
				MaxRecvMsgSizeMiB: 9223372036854775807,
				NetAddr: confignet.AddrConfig{
					Endpoint: "0.0.0.0:1234",
				},
			},
			err: "invalid max_recv_msg_size_mib value",
		},
		{
			gss: &ServerConfig{
				ReadBufferSize: -1,
				NetAddr: confignet.AddrConfig{
					Endpoint: "0.0.0.0:1234",
				},
			},
			err: "read_buffer_size value must be greater than or equal to 0",
		},
		{
			gss: &ServerConfig{
				WriteBufferSize: -1,
				NetAddr: confignet.AddrConfig{
					Endpoint: "0.0.0.0:1234",
				},
			},
			err: "write_buffer_size value must be greater than or equal to 0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.err, func(t *testing.T) {
			err := tt.gss.Validate()
			require.Error(t, err)
			assert.ErrorContains(t, err, tt.err)
		})
	}
}

func TestValidateMaxRecvMsgSizeMiB(t *testing.T) {
	tests := []struct {
		name    string
		input   int
		wantErr bool
	}{
		{
			name:  "zero is valid",
			input: 0,
		},
		{
			name:  "one MiB is valid",
			input: 1,
		},
		{
			name:  "maximum valid MiB",
			input: maxRecvMsgSizeMiBLimit,
		},
		{
			name:    "negative value",
			input:   -1,
			wantErr: true,
		},
		{
			name:    "value exceeding maximum",
			input:   maxRecvMsgSizeMiBLimit + 1,
			wantErr: true,
		},
		{
			name:    "minimum integer",
			input:   math.MinInt,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateMaxRecvMsgSizeMiB(tt.input)

			if tt.wantErr {
				require.ErrorContains(t, err, "invalid max_recv_msg_size_mib")
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestAllGrpcServerSettingsExceptAuth(t *testing.T) {
	gss := &ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint:  "localhost:1234",
			Transport: confignet.TransportTypeTCP,
		},
		TLS: configoptional.Some(configtls.ServerConfig{
			Config:       configtls.Config{},
			ClientCAFile: "",
		}),
		MaxRecvMsgSizeMiB:    1,
		MaxConcurrentStreams: 1024,
		ReadBufferSize:       1024,
		WriteBufferSize:      1024,
		Keepalive: configoptional.Some(KeepaliveServerConfig{
			ServerParameters: configoptional.Some(KeepaliveServerParameters{
				MaxConnectionIdle:     time.Second,
				MaxConnectionAge:      time.Second,
				MaxConnectionAgeGrace: time.Second,
				Time:                  time.Second,
				Timeout:               time.Second,
			}),
			EnforcementPolicy: configoptional.Some(KeepaliveEnforcementPolicy{
				MinTime:             time.Second,
				PermitWithoutStream: true,
			}),
		}),
	}
	opts, err := gss.getGrpcServerOptions(context.Background(), nil, componenttest.NewNopTelemetrySettings(), []ToServerOption{}, nil)
	require.NoError(t, err)
	assert.Len(t, opts, 10)
}

func TestGrpcServerMaxRecvMsgSizeReachesZstdDecoder(t *testing.T) {
	// The zstd decompressor allocates a window as large as the frame declares
	// before it produces any output, so it has to know what the server accepts.
	gss := &ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint:  "localhost:1234",
			Transport: confignet.TransportTypeTCP,
		},
		MaxRecvMsgSizeMiB: 64,
	}
	_, err := gss.getGrpcServerOptions(context.Background(), nil, componenttest.NewNopTelemetrySettings(), nil, nil)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, zstd.DecoderMaxWindow(), uint64(64*1024*1024))
}

func TestGrpcServerAuthSettings(t *testing.T) {
	gss := &ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint: "0.0.0.0:1234",
		},
	}
	gss.Auth = configoptional.Some(configauth.Config{
		AuthenticatorID: mockID,
	})

	extensions := map[component.ID]component.Component{
		mockID: extensionauthtest.NewNopServer(),
	}
	srv, err := gss.ToServer(context.Background(), extensions, componenttest.NewNopTelemetrySettings())
	require.NoError(t, err)
	assert.NotNil(t, srv)
}

func TestGrpcClientConfigInvalidBalancer(t *testing.T) {
	settings := ClientConfig{
		Headers: configopaque.MapList{
			{Name: "test", Value: "test"},
		},
		Endpoint:    "localhost:1234",
		Compression: "gzip",
		TLS: configtls.ClientConfig{
			Insecure: false,
		},
		Keepalive: configoptional.Some(KeepaliveClientConfig{
			Time:                time.Second,
			Timeout:             time.Second,
			PermitWithoutStream: true,
		}),
		ReadBufferSize:  1024,
		WriteBufferSize: 1024,
		WaitForReady:    true,
		BalancerName:    "test",
	}
	assert.ErrorContains(t, settings.Validate(), "invalid balancer_name: test")
}

func TestGRPCClientSettingsError(t *testing.T) {
	tests := []struct {
		settings   ClientConfig
		err        string
		extensions map[component.ID]component.Component
	}{
		{
			err: "failed to load TLS config: failed to load CA CertPool File: failed to load cert /doesnt/exist:",
			settings: ClientConfig{
				Headers:     nil,
				Endpoint:    "localhost:1234",
				Compression: "",
				TLS: configtls.ClientConfig{
					Config: configtls.Config{
						CAFile: "/doesnt/exist",
					},
					Insecure:   false,
					ServerName: "",
				},
			},
		},
		{
			err: "failed to load TLS config: failed to load TLS cert and key: for auth via TLS, provide both certificate and key, or neither",
			settings: ClientConfig{
				Headers:     nil,
				Endpoint:    "localhost:1234",
				Compression: "",
				TLS: configtls.ClientConfig{
					Config: configtls.Config{
						CertFile: "/doesnt/exist",
					},
					Insecure:   false,
					ServerName: "",
				},
			},
		},
		{
			err: "failed to resolve authenticator \"doesntexist\": authenticator not found",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				Auth:     configoptional.Some(configauth.Config{AuthenticatorID: doesntExistID}),
			},
			extensions: map[component.ID]component.Component{},
		},
		{
			err: "authentication was configured but this component or its host does not support extensions",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				Auth:     configoptional.Some(configauth.Config{AuthenticatorID: doesntExistID}),
			},
		},
		{
			err: "per-rpc credentials failure",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				TLS:      configtls.ClientConfig{Insecure: true},
				Auth:     configoptional.Some(configauth.Config{AuthenticatorID: testAuthID}),
			},
			extensions: map[component.ID]component.Component{
				testAuthID: extensionauthtest.NewErr(errors.New("per-rpc credentials failure")),
			},
		},
		{
			err: "unsupported compression type \"zlib\"",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				TLS: configtls.ClientConfig{
					Insecure: true,
				},
				Compression: "zlib",
			},
		},
		{
			err: "unsupported compression type \"deflate\"",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				TLS: configtls.ClientConfig{
					Insecure: true,
				},
				Compression: "deflate",
			},
		},
		{
			err: "unsupported compression type \"bad\"",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				TLS: configtls.ClientConfig{
					Insecure: true,
				},
				Compression: "bad",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.err, func(t *testing.T) {
			require.NoError(t, test.settings.Validate())
			_, err := test.settings.ToClientConn(context.Background(), test.extensions, componenttest.NewNopTelemetrySettings())
			require.Error(t, err)
			assert.ErrorContains(t, err, test.err)
		})
	}
}

func TestUseSecure(t *testing.T) {
	cc := &ClientConfig{
		Headers:     nil,
		Endpoint:    "",
		Compression: "",
		TLS:         configtls.ClientConfig{},
	}
	dialOpts, err := cc.getGrpcDialOptions(context.Background(), nil, componenttest.NewNopTelemetrySettings(), []ToClientConnOption{})
	require.NoError(t, err)
	assert.Len(t, dialOpts, 3)
}

func TestGRPCServerSettingsError(t *testing.T) {
	tests := []struct {
		settings ServerConfig
		err      string
	}{
		{
			err: "failed to load TLS config: failed to load CA CertPool File: failed to load cert /doesnt/exist:",
			settings: ServerConfig{
				NetAddr: confignet.AddrConfig{
					Endpoint:  "127.0.0.1:1234",
					Transport: confignet.TransportTypeTCP,
				},
				TLS: configoptional.Some(configtls.ServerConfig{
					Config: configtls.Config{
						CAFile: "/doesnt/exist",
					},
				}),
			},
		},
		{
			err: "failed to load TLS config: failed to load TLS cert and key: for auth via TLS, provide both certificate and key, or neither",
			settings: ServerConfig{
				NetAddr: confignet.AddrConfig{
					Endpoint:  "127.0.0.1:1234",
					Transport: confignet.TransportTypeTCP,
				},
				TLS: configoptional.Some(configtls.ServerConfig{
					Config: configtls.Config{
						CertFile: "/doesnt/exist",
					},
				}),
			},
		},
		{
			err: "failed to load client CA CertPool: failed to load CA /doesnt/exist:",
			settings: ServerConfig{
				NetAddr: confignet.AddrConfig{
					Endpoint:  "127.0.0.1:1234",
					Transport: confignet.TransportTypeTCP,
				},
				TLS: configoptional.Some(configtls.ServerConfig{
					ClientCAFile: "/doesnt/exist",
				}),
			},
		},
	}
	for _, test := range tests {
		t.Run(test.err, func(t *testing.T) {
			_, err := test.settings.ToServer(context.Background(), nil, componenttest.NewNopTelemetrySettings())
			assert.ErrorContains(t, err, test.err)
		})
	}
}

func TestGRPCServerSettings_ToListener_Error(t *testing.T) {
	settings := ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint:  "127.0.0.1:1234567",
			Transport: confignet.TransportTypeTCP,
		},
	}
	_, err := settings.NetAddr.Listen(context.Background())
	assert.Error(t, err)
}

func TestHTTPReception(t *testing.T) {
	tests := []struct {
		name           string
		tlsServerCreds configoptional.Optional[configtls.ServerConfig]
		tlsClientCreds configoptional.Optional[configtls.ClientConfig]
		hasError       bool
	}{
		{
			name:           "noTLS",
			tlsServerCreds: configoptional.None[configtls.ServerConfig](),
			tlsClientCreds: configoptional.Some(configtls.ClientConfig{
				Insecure: true,
			}),
		},
		{
			name: "TLS",
			tlsServerCreds: configoptional.Some(configtls.ServerConfig{
				Config: configtls.Config{
					CAFile:   filepath.Join("testdata", "ca.crt"),
					CertFile: filepath.Join("testdata", "server.crt"),
					KeyFile:  filepath.Join("testdata", "server.key"),
				},
			}),
			tlsClientCreds: configoptional.Some(configtls.ClientConfig{
				Config: configtls.Config{
					CAFile: filepath.Join("testdata", "ca.crt"),
				},
				ServerName: "localhost",
			}),
		},
		{
			name: "NoServerCertificates",
			tlsServerCreds: configoptional.Some(configtls.ServerConfig{
				Config: configtls.Config{
					CAFile: filepath.Join("testdata", "ca.crt"),
				},
			}),
			tlsClientCreds: configoptional.Some(configtls.ClientConfig{
				Config: configtls.Config{
					CAFile: filepath.Join("testdata", "ca.crt"),
				},
				ServerName: "localhost",
			}),
			hasError: true,
		},
		{
			name: "mTLS",
			tlsServerCreds: configoptional.Some(configtls.ServerConfig{
				Config: configtls.Config{
					CAFile:   filepath.Join("testdata", "ca.crt"),
					CertFile: filepath.Join("testdata", "server.crt"),
					KeyFile:  filepath.Join("testdata", "server.key"),
				},
				ClientCAFile: filepath.Join("testdata", "ca.crt"),
			}),
			tlsClientCreds: configoptional.Some(configtls.ClientConfig{
				Config: configtls.Config{
					CAFile:   filepath.Join("testdata", "ca.crt"),
					CertFile: filepath.Join("testdata", "client.crt"),
					KeyFile:  filepath.Join("testdata", "client.key"),
				},
				ServerName: "localhost",
			}),
		},
		{
			name: "NoClientCertificate",
			tlsServerCreds: configoptional.Some(configtls.ServerConfig{
				Config: configtls.Config{
					CAFile:   filepath.Join("testdata", "ca.crt"),
					CertFile: filepath.Join("testdata", "server.crt"),
					KeyFile:  filepath.Join("testdata", "server.key"),
				},
				ClientCAFile: filepath.Join("testdata", "ca.crt"),
			}),
			tlsClientCreds: configoptional.Some(configtls.ClientConfig{
				Config: configtls.Config{
					CAFile: filepath.Join("testdata", "ca.crt"),
				},
				ServerName: "localhost",
			}),
			hasError: true,
		},
		{
			name: "WrongClientCA",
			tlsServerCreds: configoptional.Some(configtls.ServerConfig{
				Config: configtls.Config{
					CAFile:   filepath.Join("testdata", "ca.crt"),
					CertFile: filepath.Join("testdata", "server.crt"),
					KeyFile:  filepath.Join("testdata", "server.key"),
				},
				ClientCAFile: filepath.Join("testdata", "server.crt"),
			}),
			tlsClientCreds: configoptional.Some(configtls.ClientConfig{
				Config: configtls.Config{
					CAFile:   filepath.Join("testdata", "ca.crt"),
					CertFile: filepath.Join("testdata", "client.crt"),
					KeyFile:  filepath.Join("testdata", "client.key"),
				},
				ServerName: "localhost",
			}),
			hasError: true,
		},
	}
	// prepare

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s, addr := (&grpcTraceServer{}).startTestServer(t, configoptional.Some(ServerConfig{
				NetAddr: confignet.AddrConfig{
					Endpoint:  "localhost:0",
					Transport: confignet.TransportTypeTCP,
				},
				TLS: test.tlsServerCreds,
			}))
			defer s.Stop()

			resp, errResp := sendTestRequest(t, ClientConfig{
				Endpoint: addr,
				TLS:      *test.tlsClientCreds.Get(),
			})
			if test.hasError {
				require.Error(t, errResp)
			} else {
				require.NoError(t, errResp)
				assert.NotNil(t, resp)
			}
		})
	}
}

func TestReceiveOnUnixDomainSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("skipping test on windows")
	}

	socketName := tempSocketName(t)
	srv, addr := (&grpcTraceServer{}).startTestServer(t, configoptional.Some(ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint:  socketName,
			Transport: confignet.TransportTypeUnix,
		},
	}))
	defer srv.Stop()

	resp, errResp := sendTestRequest(t, ClientConfig{
		Endpoint: "unix://" + addr,
		TLS: configtls.ClientConfig{
			Insecure: true,
		},
	})
	require.NoError(t, errResp)
	assert.NotNil(t, resp)
}

func TestContextWithClient(t *testing.T) {
	testCases := []struct {
		desc       string
		input      context.Context
		doMetadata bool
		expected   client.Info
	}{
		{
			desc:     "no peer information, empty client",
			input:    context.Background(),
			expected: client.Info{},
		},
		{
			desc: "existing client with IP, no peer information",
			input: client.NewContext(context.Background(), client.Info{
				Addr: &net.IPAddr{
					IP: net.IPv4(1, 2, 3, 4),
				},
			}),
			expected: client.Info{
				Addr: &net.IPAddr{
					IP: net.IPv4(1, 2, 3, 4),
				},
			},
		},
		{
			desc: "empty client, with peer information",
			input: peer.NewContext(context.Background(), &peer.Peer{
				Addr: &net.IPAddr{
					IP: net.IPv4(1, 2, 3, 4),
				},
			}),
			expected: client.Info{
				Addr: &net.IPAddr{
					IP: net.IPv4(1, 2, 3, 4),
				},
			},
		},
		{
			desc: "existing client, existing IP gets overridden with peer information",
			input: peer.NewContext(client.NewContext(context.Background(), client.Info{
				Addr: &net.IPAddr{
					IP: net.IPv4(1, 2, 3, 4),
				},
			}), &peer.Peer{
				Addr: &net.IPAddr{
					IP: net.IPv4(1, 2, 3, 5),
				},
			}),
			expected: client.Info{
				Addr: &net.IPAddr{
					IP: net.IPv4(1, 2, 3, 5),
				},
			},
		},
		{
			desc: "existing client with metadata",
			input: client.NewContext(context.Background(), client.Info{
				Metadata: client.NewMetadata(map[string][]string{"test-metadata-key": {"test-value"}}),
			}),
			doMetadata: true,
			expected: client.Info{
				Metadata: client.NewMetadata(map[string][]string{"test-metadata-key": {"test-value"}}),
			},
		},
		{
			desc: "existing client with metadata in context",
			input: metadata.NewIncomingContext(
				client.NewContext(context.Background(), client.Info{}),
				metadata.Pairs("test-metadata-key", "test-value"),
			),
			doMetadata: true,
			expected: client.Info{
				Metadata: client.NewMetadata(map[string][]string{"test-metadata-key": {"test-value"}}),
			},
		},
		{
			desc: "existing client with metadata in context, no metadata processing",
			input: metadata.NewIncomingContext(
				client.NewContext(context.Background(), client.Info{}),
				metadata.Pairs("test-metadata-key", "test-value"),
			),
			expected: client.Info{},
		},
		{
			desc: "existing client with Host and metadata",
			input: metadata.NewIncomingContext(
				client.NewContext(context.Background(), client.Info{}),
				metadata.Pairs("test-metadata-key", "test-value", ":authority", "localhost:55443"),
			),
			doMetadata: true,
			expected: client.Info{
				Metadata: client.NewMetadata(map[string][]string{"test-metadata-key": {"test-value"}, ":authority": {"localhost:55443"}, "Host": {"localhost:55443"}}),
			},
		},
	}
	for _, tt := range testCases {
		t.Run(tt.desc, func(t *testing.T) {
			cl := client.FromContext(contextWithClient(tt.input, tt.doMetadata))
			assert.Equal(t, tt.expected, cl)
		})
	}
}

func TestStreamInterceptorEnhancesClient(t *testing.T) {
	// prepare
	inCtx := peer.NewContext(context.Background(), &peer.Peer{
		Addr: &net.IPAddr{IP: net.IPv4(1, 1, 1, 1)},
	})

	stream := &mockedStream{
		ctx: inCtx,
	}

	var handlerCalled bool
	handler := func(_ any, stream grpc.ServerStream) error {
		handlerCalled = true
		cl := client.FromContext(stream.Context())
		assert.Equal(t, "1.1.1.1", cl.Addr.String())
		return nil
	}

	// test
	err := enhanceStreamWithClientInformation(false)(nil, stream, nil, handler)

	// verify
	require.NoError(t, err)
	assert.True(t, handlerCalled, "the handler should have been called")
}

type mockedStream struct {
	ctx context.Context
	grpc.ServerStream
}

func (ms *mockedStream) Context() context.Context {
	return ms.ctx
}

func TestClientInfoInterceptors(t *testing.T) {
	testCases := []struct {
		name   string
		tester func(ptraceotlp.ExportResponse, error)
	}{
		{
			// we only have unary services, we don't have any clients we could use
			// to test with streaming services
			name: "unary",
			tester: func(resp ptraceotlp.ExportResponse, errResp error) {
				require.NoError(t, errResp)
				require.NotNil(t, resp)
			},
		},
	}
	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			mock := &grpcTraceServer{}
			var addr string

			// prepare the server
			{
				var srv *grpc.Server
				srv, addr = mock.startTestServer(t, configoptional.Some(ServerConfig{
					NetAddr: confignet.AddrConfig{
						Endpoint:  "localhost:0",
						Transport: confignet.TransportTypeTCP,
					},
				}))
				defer srv.Stop()
			}

			// prepare the client and execute a RPC
			{
				resp, errResp := sendTestRequest(t, ClientConfig{
					Endpoint: addr,
					TLS: configtls.ClientConfig{
						Insecure: true,
					},
				})

				// test
				tt.tester(resp, errResp)
			}

			// verify
			cl := client.FromContext(mock.recordedContext)

			// the client address is something like 127.0.0.1:41086
			assert.Contains(t, cl.Addr.String(), "127.0.0.1")
		})
	}
}

func TestClientInfoInterceptorBeforeAuth(t *testing.T) {
	mock := &grpcTraceServer{}
	var addr string
	var authCalled bool

	type serverAuthExtension struct {
		component.StartFunc
		component.ShutdownFunc
		extensionauth.Server
	}

	// prepare the server
	{
		var srv *grpc.Server
		srv, addr = mock.startTestServerWithExtensions(t, configoptional.Some(ServerConfig{
			NetAddr: confignet.AddrConfig{
				Endpoint:  "localhost:0",
				Transport: confignet.TransportTypeTCP,
			},
			Auth: configoptional.Some(configauth.Config{
				AuthenticatorID: mockID,
			}),
		}), map[component.ID]component.Component{
			mockID: serverAuthExtension{
				Server: newMockAuthServer(
					func(ctx context.Context, _ map[string][]string) (context.Context, error) {
						// verify that client info is populated before auth
						authCalled = true
						cl := client.FromContext(ctx)
						assert.NotNil(t, cl.Addr)
						return ctx, nil
					},
				),
			},
		})
		defer srv.Stop()
	}

	// prepare the client and execute a RPC
	{
		_, errResp := sendTestRequest(t, ClientConfig{
			Endpoint: addr,
			TLS: configtls.ClientConfig{
				Insecure: true,
			},
		})
		require.NoError(t, errResp)
	}

	assert.True(t, authCalled)
}

func TestDefaultUnaryInterceptorAuthSucceeded(t *testing.T) {
	// prepare
	handlerCalled := false
	authCalled := false
	expectedAuthData := new(struct{ client.AuthData })
	authFunc := func(ctx context.Context, _ map[string][]string) (context.Context, error) {
		authCalled = true
		cl := client.FromContext(ctx)
		cl.Auth = expectedAuthData
		ctx = client.NewContext(ctx, cl)
		return ctx, nil
	}
	handler := func(ctx context.Context, _ any) (any, error) {
		handlerCalled = true
		cl := client.FromContext(ctx)
		assert.Equal(t, expectedAuthData, cl.Auth)
		return nil, nil
	}
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "some-auth-data"))
	interceptor := authUnaryServerInterceptor(newMockAuthServer(authFunc))

	// test
	res, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{}, handler)

	// verify
	assert.Nil(t, res)
	require.NoError(t, err)
	assert.True(t, authCalled)
	assert.True(t, handlerCalled)
}

func TestDefaultUnaryInterceptorAuthFailure(t *testing.T) {
	// prepare
	authCalled := false
	expectedErr := errors.New("not authenticated")
	authFunc := func(context.Context, map[string][]string) (context.Context, error) {
		authCalled = true
		return context.Background(), expectedErr
	}
	handler := func(context.Context, any) (any, error) {
		assert.FailNow(t, "the handler should not have been called on auth failure!")
		return nil, nil
	}
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "some-auth-data"))
	interceptor := authUnaryServerInterceptor(newMockAuthServer(authFunc))

	// test
	res, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{}, handler)

	// verify
	assert.Nil(t, res)
	require.ErrorContains(t, err, expectedErr.Error())
	assert.Equal(t, codes.Unauthenticated, status.Code(err))
	assert.True(t, authCalled)
}

func TestDefaultUnaryInterceptorAuthFailureWithStatusErr(t *testing.T) {
	// prepare
	authCalled := false
	expectedStatusErr := status.New(codes.Unavailable, "unavailable")
	authFunc := func(context.Context, map[string][]string) (context.Context, error) {
		authCalled = true
		return context.Background(), expectedStatusErr.Err()
	}
	handler := func(context.Context, any) (any, error) {
		assert.FailNow(t, "the handler should not have been called on auth failure!")
		return nil, nil
	}
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "some-auth-data"))
	interceptor := authUnaryServerInterceptor(newMockAuthServer(authFunc))

	// test
	res, err := interceptor(ctx, nil, &grpc.UnaryServerInfo{}, handler)

	// verify
	assert.Nil(t, res)
	require.ErrorContains(t, err, expectedStatusErr.Err().Error())
	assert.Equal(t, codes.Unavailable, status.Code(err))
	assert.True(t, authCalled)
}

func TestDefaultUnaryInterceptorMissingMetadata(t *testing.T) {
	// prepare
	authFunc := func(context.Context, map[string][]string) (context.Context, error) {
		assert.FailNow(t, "the auth func should not have been called!")
		return context.Background(), nil
	}
	handler := func(context.Context, any) (any, error) {
		assert.FailNow(t, "the handler should not have been called!")
		return nil, nil
	}
	interceptor := authUnaryServerInterceptor(newMockAuthServer(authFunc))

	// test
	res, err := interceptor(context.Background(), nil, &grpc.UnaryServerInfo{}, handler)

	// verify
	assert.Nil(t, res)
	assert.Equal(t, errMetadataNotFound, err)
}

func TestDefaultStreamInterceptorAuthSucceeded(t *testing.T) {
	// prepare
	handlerCalled := false
	authCalled := false
	expectedAuthData := new(struct{ client.AuthData })
	authFunc := func(ctx context.Context, _ map[string][]string) (context.Context, error) {
		authCalled = true
		cl := client.FromContext(ctx)
		cl.Auth = expectedAuthData
		ctx = client.NewContext(ctx, cl)
		return ctx, nil
	}
	handler := func(_ any, stream grpc.ServerStream) error {
		// ensure that the client information is propagated down to the underlying stream
		cl := client.FromContext(stream.Context())
		assert.Equal(t, expectedAuthData, cl.Auth)
		handlerCalled = true
		return nil
	}
	streamServer := &mockServerStream{
		ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "some-auth-data")),
	}
	interceptor := authStreamServerInterceptor(newMockAuthServer(authFunc))

	// test
	err := interceptor(nil, streamServer, &grpc.StreamServerInfo{}, handler)

	// verify
	require.NoError(t, err)
	assert.True(t, authCalled)
	assert.True(t, handlerCalled)
}

func TestDefaultStreamInterceptorAuthFailureWithStatusErr(t *testing.T) {
	// prepare
	authCalled := false
	expectedStatusErr := status.New(codes.Unavailable, "unavailable")
	authFunc := func(context.Context, map[string][]string) (context.Context, error) {
		authCalled = true
		return context.Background(), expectedStatusErr.Err()
	}
	handler := func(any, grpc.ServerStream) error {
		assert.FailNow(t, "the handler should not have been called on auth failure!")
		return nil
	}
	streamServer := &mockServerStream{
		ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "some-auth-data")),
	}
	interceptor := authStreamServerInterceptor(newMockAuthServer(authFunc))

	// test
	err := interceptor(nil, streamServer, &grpc.StreamServerInfo{}, handler)

	// verify
	require.ErrorContains(t, err, expectedStatusErr.Err().Error()) // unfortunately, grpc errors don't wrap the original ones
	assert.Equal(t, codes.Unavailable, status.Code(err))
	assert.True(t, authCalled)
}

func TestDefaultStreamInterceptorAuthFailure(t *testing.T) {
	// prepare
	authCalled := false
	expectedErr := errors.New("not authenticated")
	authFunc := func(context.Context, map[string][]string) (context.Context, error) {
		authCalled = true
		return context.Background(), expectedErr
	}
	handler := func(any, grpc.ServerStream) error {
		assert.FailNow(t, "the handler should not have been called on auth failure!")
		return nil
	}
	streamServer := &mockServerStream{
		ctx: metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "some-auth-data")),
	}
	interceptor := authStreamServerInterceptor(newMockAuthServer(authFunc))

	// test
	err := interceptor(nil, streamServer, &grpc.StreamServerInfo{}, handler)

	// verify
	require.ErrorContains(t, err, expectedErr.Error()) // unfortunately, grpc errors don't wrap the original ones
	assert.Equal(t, codes.Unauthenticated, status.Code(err))
	assert.True(t, authCalled)
}

func TestDefaultStreamInterceptorMissingMetadata(t *testing.T) {
	// prepare
	authFunc := func(context.Context, map[string][]string) (context.Context, error) {
		assert.FailNow(t, "the auth func should not have been called!")
		return context.Background(), nil
	}
	handler := func(any, grpc.ServerStream) error {
		assert.FailNow(t, "the handler should not have been called!")
		return nil
	}
	streamServer := &mockServerStream{
		ctx: context.Background(),
	}
	interceptor := authStreamServerInterceptor(newMockAuthServer(authFunc))

	// test
	err := interceptor(nil, streamServer, &grpc.StreamServerInfo{}, handler)

	// verify
	assert.Equal(t, errMetadataNotFound, err)
}

func TestServerInstrumentsOnlyRegisteredMethods(t *testing.T) {
	telemetry := componenttest.NewTelemetry()
	t.Cleanup(func() { require.NoError(t, telemetry.Shutdown(context.Background())) })

	cfg := ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint:  "localhost:0",
			Transport: confignet.TransportTypeTCP,
		},
	}
	listener, err := cfg.NetAddr.Listen(context.Background())
	require.NoError(t, err)
	srv, err := cfg.ToServer(context.Background(), nil, telemetry.NewTelemetrySettings())
	require.NoError(t, err)
	ptraceotlp.RegisterGRPCServer(srv, &grpcTraceServer{})
	go func() {
		_ = srv.Serve(listener)
	}()
	defer srv.Stop()

	clientCfg := ClientConfig{
		Endpoint: listener.Addr().String(),
		TLS: configtls.ClientConfig{
			Insecure: true,
		},
	}
	conn, err := clientCfg.ToClientConn(context.Background(), nil, componenttest.NewNopTelemetrySettings())
	require.NoError(t, err)
	defer func() { assert.NoError(t, conn.Close()) }()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// A registered method is traced, and its span ends with the call.
	_, err = ptraceotlp.NewGRPCClient(conn).Export(ctx, ptraceotlp.NewExportRequest(), grpc.WaitForReady(true))
	require.NoError(t, err)
	require.Len(t, telemetry.SpanRecorder.Started(), 1)
	// grpc-go ends the span in a deferred function that runs after the response
	// is sent, so the client can return before the server has ended the span.
	require.Eventually(t, func() bool {
		return len(telemetry.SpanRecorder.Ended()) == 1
	}, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, "opentelemetry.proto.collector.trace.v1.TraceService/Export", telemetry.SpanRecorder.Ended()[0].Name())

	// grpc-go answers an unknown service or method without ever ending the
	// span the stats handler would start for it, so no span must be started.
	for _, method := range []string{
		"/unknown.Service/Export",
		"/opentelemetry.proto.collector.trace.v1.TraceService/Unknown",
	} {
		err = conn.Invoke(ctx, method, &emptypb.Empty{}, &emptypb.Empty{})
		assert.Equal(t, codes.Unimplemented, status.Code(err), method)
	}
	assert.Len(t, telemetry.SpanRecorder.Started(), 1)
	assert.Len(t, telemetry.SpanRecorder.Ended(), 1)
}

type mockServerStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (m *mockServerStream) Context() context.Context {
	return m.ctx
}

type grpcTraceServer struct {
	ptraceotlp.UnimplementedGRPCServer
	recordedContext context.Context
}

func (gts *grpcTraceServer) Export(ctx context.Context, _ ptraceotlp.ExportRequest) (ptraceotlp.ExportResponse, error) {
	gts.recordedContext = ctx
	return ptraceotlp.NewExportResponse(), nil
}

func (gts *grpcTraceServer) startTestServer(t *testing.T, gss configoptional.Optional[ServerConfig]) (*grpc.Server, string) {
	return gts.startTestServerWithExtensions(t, gss, nil)
}

func (gts *grpcTraceServer) startTestServerWithExtensions(t *testing.T, gss configoptional.Optional[ServerConfig], extensions map[component.ID]component.Component, _ ...ToServerOption) (*grpc.Server, string) {
	listener, err := gss.Get().NetAddr.Listen(context.Background())
	require.NoError(t, err)
	server, err := gss.Get().ToServer(context.Background(), extensions, componenttest.NewNopTelemetrySettings())
	require.NoError(t, err)
	registrar, err := gss.Get().ServiceRegistrar(context.Background(), extensions, server)
	require.NoError(t, err)
	ptraceotlp.RegisterGRPCService(registrar, gts)
	go func() {
		_ = server.Serve(listener)
	}()
	return server, listener.Addr().String()
}

func (gts *grpcTraceServer) startTestServerWithExtensionsError(_ *testing.T, gss ServerConfig, extensions map[component.ID]component.Component, opts ...ToServerOption) (*grpc.Server, error) {
	listener, err := gss.NetAddr.Listen(context.Background())
	if err != nil {
		return nil, err
	}
	defer listener.Close()

	server, err := gss.ToServer(context.Background(), extensions, componenttest.NewNopTelemetrySettings(), opts...)
	if err != nil {
		return nil, err
	}

	ptraceotlp.RegisterGRPCServer(server, gts)
	return server, nil
}

// sendTestRequest issues a ptraceotlp export request and captures metadata.
func sendTestRequest(t *testing.T, cc ClientConfig) (ptraceotlp.ExportResponse, error) {
	return sendTestRequestWithExtensions(t, cc, nil)
}

// sendTestRequestWithExtensions is similar to sendTestRequest but allows specifying the host
func sendTestRequestWithExtensions(t *testing.T, cc ClientConfig, extensions map[component.ID]component.Component) (ptraceotlp.ExportResponse, error) {
	grpcClientConn, errClient := cc.ToClientConn(context.Background(), extensions, componenttest.NewNopTelemetrySettings())
	require.NoError(t, errClient)
	defer func() { assert.NoError(t, grpcClientConn.Close()) }()
	c := ptraceotlp.NewGRPCClient(grpcClientConn)
	ctx, cancelFunc := context.WithTimeout(context.Background(), 2*time.Second)
	resp, errResp := c.Export(ctx, ptraceotlp.NewExportRequest(), grpc.WaitForReady(true))
	cancelFunc()
	return resp, errResp
}

// tempSocketName provides a temporary Unix socket name for testing.
func tempSocketName(t *testing.T) string {
	// The socket path length limit on macOS is 104 characters. Using `os.TempDir` to produce a shorter file path (#12639)
	tmpfile, err := os.CreateTemp(os.TempDir(), "sock")
	require.NoError(t, err)
	require.NoError(t, tmpfile.Close())
	socket := tmpfile.Name()
	require.NoError(t, os.Remove(socket))
	return socket
}

func TestGrpcClientUserAgent(t *testing.T) {
	cc := &ClientConfig{
		TLS: configtls.ClientConfig{
			Insecure: true,
		},
		UserAgent: "my-distribution/1.0",
	}
	opts, err := cc.getGrpcDialOptions(
		context.Background(),
		nil,
		componenttest.NewNopTelemetrySettings(),
		[]ToClientConnOption{},
	)
	require.NoError(t, err)
	/* Expecting 3 DialOptions:
	 * - WithDefaultCallOptions (WaitForReady)
	 * - WithTransportCredentials (TLS)
	 * - WithStatsHandler (always, for self-telemetry)
	 * - WithUserAgent (from UserAgent field)
	 */
	assert.Len(t, opts, 4)
}

// countingGzipName is the name of a gzip compressor that counts decompressions.
const countingGzipName = "counting-gzip"

var (
	countingGzipOnce         sync.Once
	countingGzipDecompresses atomic.Int64
)

type countingGzip struct {
	encoding.Compressor
}

func (countingGzip) Name() string { return countingGzipName }

func (c countingGzip) Decompress(r io.Reader) (io.Reader, error) {
	countingGzipDecompresses.Add(1)
	return c.Compressor.Decompress(r)
}

// TestSlowAuthDoesNotBlockOtherRPCs verifies that an authenticator that takes a long time
// only delays its own RPC, and not the others sharing the connection.
func TestSlowAuthDoesNotBlockOtherRPCs(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	mock := &grpcTraceServer{}
	srv, addr := mock.startTestServerWithExtensions(t, configoptional.Some(ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint:  "localhost:0",
			Transport: confignet.TransportTypeTCP,
		},
		Auth: configoptional.Some(configauth.Config{AuthenticatorID: mockID}),
	}), map[component.ID]component.Component{
		mockID: struct {
			component.StartFunc
			component.ShutdownFunc
			extensionauth.Server
		}{
			Server: newMockAuthServer(func(ctx context.Context, headers map[string][]string) (context.Context, error) {
				if len(headers["slow"]) > 0 {
					close(started)
					<-release
				}
				return ctx, nil
			}),
		},
	})
	defer srv.Stop()

	conn, err := (&ClientConfig{
		Endpoint: addr,
		TLS:      configtls.ClientConfig{Insecure: true},
	}).ToClientConn(context.Background(), nil, componenttest.NewNopTelemetrySettings())
	require.NoError(t, err)
	defer func() { assert.NoError(t, conn.Close()) }()
	client := ptraceotlp.NewGRPCClient(conn)

	slowDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(metadata.AppendToOutgoingContext(context.Background(), "slow", "1"), 10*time.Second)
		defer cancel()
		_, inErr := client.Export(ctx, ptraceotlp.NewExportRequest(), grpc.WaitForReady(true))
		slowDone <- inErr
	}()
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err = client.Export(ctx, ptraceotlp.NewExportRequest())
	require.NoError(t, err, "an RPC on the same connection was blocked by a slow authenticator")

	close(release)
	require.NoError(t, <-slowDone)
}

// TestAuthRejectsBeforeDecompressionAllSignals verifies, for every OTLP signal, that a
// request the authenticator rejects is not decompressed first.
func TestAuthRejectsBeforeDecompressionAllSignals(t *testing.T) {
	countingGzipOnce.Do(func() {
		encoding.RegisterCompressor(countingGzip{Compressor: encoding.GetCompressor("gzip")})
	})
	// An empty message is never compressed, so the requests need a body.
	body := strings.Repeat("a", 1024)
	callOpts := []grpc.CallOption{grpc.UseCompressor(countingGzipName), grpc.WaitForReady(true)}

	tests := []struct {
		name     string
		register func(grpc.ServiceRegistrar)
		export   func(context.Context, *grpc.ClientConn) error
	}{
		{
			name: "traces",
			register: func(r grpc.ServiceRegistrar) {
				ptraceotlp.RegisterGRPCService(r, &ptraceotlp.UnimplementedGRPCServer{})
			},
			export: func(ctx context.Context, conn *grpc.ClientConn) error {
				td := ptrace.NewTraces()
				td.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty().Spans().AppendEmpty().SetName(body)
				_, err := ptraceotlp.NewGRPCClient(conn).Export(ctx, ptraceotlp.NewExportRequestFromTraces(td), callOpts...)
				return err
			},
		},
		{
			name: "metrics",
			register: func(r grpc.ServiceRegistrar) {
				pmetricotlp.RegisterGRPCService(r, &pmetricotlp.UnimplementedGRPCServer{})
			},
			export: func(ctx context.Context, conn *grpc.ClientConn) error {
				md := pmetric.NewMetrics()
				md.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty().Metrics().AppendEmpty().SetName(body)
				_, err := pmetricotlp.NewGRPCClient(conn).Export(ctx, pmetricotlp.NewExportRequestFromMetrics(md), callOpts...)
				return err
			},
		},
		{
			name: "logs",
			register: func(r grpc.ServiceRegistrar) {
				plogotlp.RegisterGRPCService(r, &plogotlp.UnimplementedGRPCServer{})
			},
			export: func(ctx context.Context, conn *grpc.ClientConn) error {
				ld := plog.NewLogs()
				ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty().Body().SetStr(body)
				_, err := plogotlp.NewGRPCClient(conn).Export(ctx, plogotlp.NewExportRequestFromLogs(ld), callOpts...)
				return err
			},
		},
		{
			name: "profiles",
			register: func(r grpc.ServiceRegistrar) {
				pprofileotlp.RegisterGRPCService(r, &pprofileotlp.UnimplementedGRPCServer{})
			},
			export: func(ctx context.Context, conn *grpc.ClientConn) error {
				pd := pprofile.NewProfiles()
				pd.Dictionary().StringTable().Append("", body)
				_, err := pprofileotlp.NewGRPCClient(conn).Export(ctx, pprofileotlp.NewExportRequestFromProfiles(pd), callOpts...)
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			countingGzipDecompresses.Store(0)
			var authCalls atomic.Int64

			sc := ServerConfig{
				NetAddr: confignet.AddrConfig{
					Endpoint:  "localhost:0",
					Transport: confignet.TransportTypeTCP,
				},
				Auth: configoptional.Some(configauth.Config{AuthenticatorID: mockID}),
			}
			listener, err := sc.NetAddr.Listen(context.Background())
			require.NoError(t, err)
			extensions := map[component.ID]component.Component{
				mockID: struct {
					component.StartFunc
					component.ShutdownFunc
					extensionauth.Server
				}{
					Server: newMockAuthServer(func(context.Context, map[string][]string) (context.Context, error) {
						authCalls.Add(1)
						return nil, errors.New("not authenticated")
					}),
				},
			}
			srv, err := sc.ToServer(context.Background(), extensions, componenttest.NewNopTelemetrySettings())
			require.NoError(t, err)
			registrar, err := sc.ServiceRegistrar(context.Background(), extensions, srv)
			require.NoError(t, err)
			tt.register(registrar)
			go func() { _ = srv.Serve(listener) }()
			defer srv.Stop()

			conn, err := (&ClientConfig{
				Endpoint: listener.Addr().String(),
				TLS:      configtls.ClientConfig{Insecure: true},
			}).ToClientConn(context.Background(), nil, componenttest.NewNopTelemetrySettings())
			require.NoError(t, err)
			defer func() { assert.NoError(t, conn.Close()) }()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err = tt.export(ctx, conn)

			assert.Equal(t, codes.Unauthenticated, status.Code(err))
			assert.EqualValues(t, 1, authCalls.Load(), "the authenticator should run exactly once")
			assert.Zero(t, countingGzipDecompresses.Load(), "the request was decompressed before it was authenticated")
		})
	}
}
