// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package confighttp

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"go.opentelemetry.io/collector/client"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configauth"
	"go.opentelemetry.io/collector/config/configcompression"
	"go.opentelemetry.io/collector/config/configmiddleware"
	"go.opentelemetry.io/collector/config/configopaque"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configtls"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"
	"go.opentelemetry.io/collector/extension"
	"go.opentelemetry.io/collector/extension/extensionauth"
	"go.opentelemetry.io/collector/extension/extensionauth/extensionauthtest"
	"go.opentelemetry.io/collector/extension/extensionmiddleware"
	"go.opentelemetry.io/collector/extension/extensionmiddleware/extensionmiddlewaretest"
)

var (
	testAuthID    = component.MustNewID("testauth")
	mockID        = component.MustNewID("mock")
	dummyID       = component.MustNewID("dummy")
	nonExistingID = component.MustNewID("nonexisting")
	// Omit TracerProvider and MeterProvider in TelemetrySettings as otelhttp.Transport cannot be introspected
	nilProvidersSettings = component.TelemetrySettings{Logger: zap.NewNop()}
)

func TestAllHTTPClientSettings(t *testing.T) {
	extensions := map[component.ID]component.Component{
		testAuthID: extensionauthtest.NewNopClient(),
	}

	maxIdleConns := 50
	maxIdleConnsPerHost := 40
	maxConnsPerHost := 45
	idleConnTimeout := 30 * time.Second
	http2PingTimeout := 5 * time.Second
	tests := []struct {
		name        string
		settings    ClientConfig
		shouldError bool
	}{
		{
			name: "all_valid_settings",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				TLS: configtls.ClientConfig{
					Insecure: false,
				},
				ReadBufferSize:  1024,
				WriteBufferSize: 512,
				Keepalive: configoptional.Some(KeepaliveClientConfig{
					IdleConnTimeout:     idleConnTimeout,
					MaxIdleConns:        maxIdleConns,
					MaxIdleConnsPerHost: maxIdleConnsPerHost,
				}),
				MaxConnsPerHost:      maxConnsPerHost,
				Compression:          "",
				Cookies:              configoptional.Some(CookiesConfig{}),
				HTTP2ReadIdleTimeout: idleConnTimeout,
				HTTP2PingTimeout:     http2PingTimeout,
			},
			shouldError: false,
		},
		{
			name: "all_valid_settings_http2_enabled",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				TLS: configtls.ClientConfig{
					Insecure: false,
				},
				ReadBufferSize:  1024,
				WriteBufferSize: 512,
				Keepalive: configoptional.Some(KeepaliveClientConfig{
					IdleConnTimeout:     idleConnTimeout,
					MaxIdleConns:        maxIdleConns,
					MaxIdleConnsPerHost: maxIdleConnsPerHost,
				}),
				MaxConnsPerHost:      maxConnsPerHost,
				ForceAttemptHTTP2:    true,
				Compression:          "",
				Cookies:              configoptional.Some(CookiesConfig{}),
				HTTP2ReadIdleTimeout: idleConnTimeout,
				HTTP2PingTimeout:     http2PingTimeout,
			},
			shouldError: false,
		},
		{
			name: "all_valid_settings_with_none_compression",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				TLS: configtls.ClientConfig{
					Insecure: false,
				},
				ReadBufferSize:  1024,
				WriteBufferSize: 512,
				Keepalive: configoptional.Some(KeepaliveClientConfig{
					IdleConnTimeout:     idleConnTimeout,
					MaxIdleConns:        maxIdleConns,
					MaxIdleConnsPerHost: maxIdleConnsPerHost,
				}),
				MaxConnsPerHost:      maxConnsPerHost,
				Compression:          "none",
				HTTP2ReadIdleTimeout: idleConnTimeout,
				HTTP2PingTimeout:     http2PingTimeout,
			},
			shouldError: false,
		},
		{
			name: "all_valid_settings_with_gzip_compression",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				TLS: configtls.ClientConfig{
					Insecure: false,
				},
				ReadBufferSize:       1024,
				WriteBufferSize:      512,
				MaxConnsPerHost:      maxConnsPerHost,
				Compression:          "gzip",
				HTTP2ReadIdleTimeout: idleConnTimeout,
				HTTP2PingTimeout:     http2PingTimeout,
			},
			shouldError: false,
		},
		{
			name: "all_valid_settings_http2_health_check",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				TLS: configtls.ClientConfig{
					Insecure: false,
				},
				ReadBufferSize:       1024,
				WriteBufferSize:      512,
				MaxConnsPerHost:      maxConnsPerHost,
				Compression:          "gzip",
				HTTP2ReadIdleTimeout: idleConnTimeout,
				HTTP2PingTimeout:     http2PingTimeout,
			},
			shouldError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel := componenttest.NewNopTelemetrySettings()
			tel.TracerProvider = nil
			client, err := tt.settings.ToClient(context.Background(), extensions, tel)
			if tt.shouldError {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			switch transport := client.Transport.(type) {
			case *http.Transport:
				assert.Equal(t, 1024, transport.ReadBufferSize)
				assert.Equal(t, 512, transport.WriteBufferSize)
				assert.Equal(t, 50, transport.MaxIdleConns)
				assert.Equal(t, 40, transport.MaxIdleConnsPerHost)
				assert.Equal(t, 45, transport.MaxConnsPerHost)
				assert.Equal(t, 30*time.Second, transport.IdleConnTimeout)
			case *compressRoundTripper:
				assert.EqualValues(t, "gzip", transport.compressionType)
			}
		})
	}
}

func TestPartialHTTPClientSettings(t *testing.T) {
	extensions := map[component.ID]component.Component{
		testAuthID: extensionauthtest.NewNopClient(),
	}

	tests := []struct {
		name        string
		settings    ClientConfig
		shouldError bool
	}{
		{
			name: "valid_partial_settings",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				TLS: configtls.ClientConfig{
					Insecure: false,
				},
				Keepalive:       configoptional.Some(NewDefaultKeepaliveClientConfig()),
				ReadBufferSize:  1024,
				WriteBufferSize: 512,
			},
			shouldError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel := componenttest.NewNopTelemetrySettings()
			tel.TracerProvider = nil
			client, err := tt.settings.ToClient(context.Background(), extensions, tel)
			require.NoError(t, err)
			transport := client.Transport.(*http.Transport)
			assert.Equal(t, 1024, transport.ReadBufferSize)
			assert.Equal(t, 512, transport.WriteBufferSize)
			assert.Equal(t, 100, transport.MaxIdleConns)
			assert.Equal(t, 0, transport.MaxIdleConnsPerHost)
			assert.Equal(t, 0, transport.MaxConnsPerHost)
			assert.Equal(t, 90*time.Second, transport.IdleConnTimeout)
			assert.False(t, transport.DisableKeepAlives)
		})
	}
}

func TestDefaultHTTPClientSettings(t *testing.T) {
	httpClientSettings := NewDefaultClientConfig()
	assert.Equal(t, 100, httpClientSettings.Keepalive.Get().MaxIdleConns)
	assert.Equal(t, 90*time.Second, httpClientSettings.Keepalive.Get().IdleConnTimeout)
}

func TestProxyURL(t *testing.T) {
	testCases := []struct {
		name        string
		proxyURL    string
		expectedURL *url.URL
		err         bool
	}{
		{
			name:        "default config",
			expectedURL: nil,
		},
		{
			name:        "proxy is set",
			proxyURL:    "http://proxy.example.com:8080",
			expectedURL: &url.URL{Scheme: "http", Host: "proxy.example.com:8080"},
		},
		{
			name:     "proxy is invalid",
			proxyURL: "://example.com",
			err:      true,
		},
	}
	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			s := NewDefaultClientConfig()
			s.ProxyURL = tt.proxyURL

			tel := componenttest.NewNopTelemetrySettings()
			tel.TracerProvider = nil
			client, err := s.ToClient(context.Background(), nil, tel)

			if tt.err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}

			if err == nil {
				transport := client.Transport.(*http.Transport)
				require.NotNil(t, transport.Proxy)

				url, err := transport.Proxy(&http.Request{URL: &url.URL{Scheme: "http", Host: "example.com"}})
				require.NoError(t, err)

				if tt.expectedURL == nil {
					assert.Nil(t, url)
				} else {
					require.NotNil(t, url)
					assert.Equal(t, tt.expectedURL, url)
				}
			}
		})
	}
}

func TestHTTPClientSettingsError(t *testing.T) {
	extensions := map[component.ID]component.Component{}
	tests := []struct {
		settings ClientConfig
		err      string
	}{
		{
			err: "^failed to load TLS config: failed to load CA CertPool File: failed to load cert /doesnt/exist:",
			settings: ClientConfig{
				Endpoint: "",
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
			err: "^failed to load TLS config: failed to load TLS cert and key: for auth via TLS, provide both certificate and key, or neither",
			settings: ClientConfig{
				Endpoint: "",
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
			err: "failed to resolve authenticator \"dummy\": authenticator not found",
			settings: ClientConfig{
				Endpoint: "https://localhost:1234/v1/traces",
				Auth:     configoptional.Some(configauth.Config{AuthenticatorID: dummyID}),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.err, func(t *testing.T) {
			_, err := tt.settings.ToClient(context.Background(), extensions, componenttest.NewNopTelemetrySettings())
			assert.Regexp(t, tt.err, err)
		})
	}
}

var _ http.RoundTripper = &customRoundTripper{}

type customRoundTripper struct{}

func (c *customRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, nil
}

var (
	_ extensionauth.HTTPClient = (*mockClient)(nil)
	_ extension.Extension      = (*mockClient)(nil)
)

type mockClient struct {
	component.StartFunc
	component.ShutdownFunc
}

// RoundTripper implements extensionauth.HTTPClient.
func (m *mockClient) RoundTripper(http.RoundTripper) (http.RoundTripper, error) {
	return &customRoundTripper{}, nil
}

func TestHTTPClientSettingWithAuthConfig(t *testing.T) {
	tests := []struct {
		name       string
		shouldErr  bool
		settings   ClientConfig
		extensions map[component.ID]component.Component
	}{
		{
			name: "no_auth_extension_enabled",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				Auth:     configoptional.None[configauth.Config](),
			},
			shouldErr: false,
			extensions: map[component.ID]component.Component{
				mockID: extensionauthtest.NewNopClient(),
			},
		},
		{
			name: "with_auth_configuration_and_no_extension",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				Auth:     configoptional.Some(configauth.Config{AuthenticatorID: dummyID}),
			},
			shouldErr: true,
			extensions: map[component.ID]component.Component{
				mockID: extensionauthtest.NewNopClient(),
			},
		},
		{
			name: "with_auth_configuration_and_no_extension_map",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				Auth:     configoptional.Some(configauth.Config{AuthenticatorID: dummyID}),
			},
			shouldErr: true,
		},
		{
			name: "with_auth_configuration_has_extension",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				Auth:     configoptional.Some(configauth.Config{AuthenticatorID: mockID}),
			},
			shouldErr: false,
			extensions: map[component.ID]component.Component{
				mockID: &mockClient{},
			},
		},
		{
			name: "with_auth_configuration_has_extension_and_headers",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				Auth:     configoptional.Some(configauth.Config{AuthenticatorID: mockID}),
				Headers: configopaque.MapList{
					{Name: "foo", Value: "bar"},
				},
			},
			shouldErr: false,
			extensions: map[component.ID]component.Component{
				mockID: &mockClient{},
			},
		},
		{
			name: "with_auth_configuration_has_extension_and_compression",
			settings: ClientConfig{
				Endpoint:    "localhost:1234",
				Auth:        configoptional.Some(configauth.Config{AuthenticatorID: mockID}),
				Compression: configcompression.TypeGzip,
			},
			shouldErr: false,
			extensions: map[component.ID]component.Component{
				mockID: &mockClient{},
			},
		},
		{
			name: "with_auth_configuration_has_err_extension",
			settings: ClientConfig{
				Endpoint: "localhost:1234",
				Auth:     configoptional.Some(configauth.Config{AuthenticatorID: mockID}),
			},
			shouldErr: true,
			extensions: map[component.ID]component.Component{
				mockID: extensionauthtest.NewErr(errors.New("error")),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Omit TracerProvider and MeterProvider in TelemetrySettings as otelhttp.Transport cannot be introspected
			client, err := tt.settings.ToClient(context.Background(), tt.extensions, nilProvidersSettings)
			if tt.shouldErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, client)
			transport := client.Transport

			// Compression should wrap Auth, unwrap it
			if tt.settings.Compression.IsCompressed() {
				ct, ok := transport.(*compressRoundTripper)
				assert.True(t, ok)
				assert.Equal(t, tt.settings.Compression, ct.compressionType)
				transport = ct.rt
			}

			// Headers should wrap Auth, unwrap it
			if tt.settings.Headers != nil {
				ht, ok := transport.(*headerRoundTripper)
				assert.True(t, ok)
				assert.Equal(t, tt.settings.Headers, ht.headers)
				transport = ht.transport
			}

			if tt.settings.Auth.HasValue() {
				_, ok := transport.(*customRoundTripper)
				assert.True(t, ok)
			}
		})
	}
}

func TestHTTPClientHeaders(t *testing.T) {
	tests := []struct {
		name    string
		headers configopaque.MapList
	}{
		{
			name: "with_headers",
			headers: configopaque.MapList{
				{Name: "header1", Value: "value1"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tt.headers.Iter {
					assert.Equal(t, r.Header.Get(k), string(v))
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()
			serverURL, _ := url.Parse(server.URL)
			setting := ClientConfig{
				Endpoint:        serverURL.String(),
				TLS:             configtls.ClientConfig{},
				ReadBufferSize:  0,
				WriteBufferSize: 0,
				Timeout:         0,
				Headers:         tt.headers,
			}
			client, _ := setting.ToClient(context.Background(), nil, componenttest.NewNopTelemetrySettings())
			req, err := http.NewRequest(http.MethodGet, setting.Endpoint, http.NoBody)
			require.NoError(t, err)
			_, err = client.Do(req)
			assert.NoError(t, err)
		})
	}
}

func TestHTTPClientHostHeader(t *testing.T) {
	hostHeader := "th"
	tt := struct {
		name    string
		headers configopaque.MapList
	}{
		name: "with_host_header",
		headers: configopaque.MapList{
			{Name: "Host", Value: configopaque.String(hostHeader)},
		},
	}

	t.Run(tt.name, func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, hostHeader, r.Host)
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()
		serverURL, _ := url.Parse(server.URL)
		setting := ClientConfig{
			Endpoint:        serverURL.String(),
			TLS:             configtls.ClientConfig{},
			ReadBufferSize:  0,
			WriteBufferSize: 0,
			Timeout:         0,
			Headers:         tt.headers,
		}
		client, _ := setting.ToClient(context.Background(), nil, componenttest.NewNopTelemetrySettings())
		req, err := http.NewRequest(http.MethodGet, setting.Endpoint, http.NoBody)
		require.NoError(t, err)
		_, err = client.Do(req)
		assert.NoError(t, err)
	})
}

func TestHTTPClientResponseHeaderLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size := http.DefaultMaxHeaderBytes / 2
		if r.URL.Path == "/large" {
			size = 2 * http.DefaultMaxHeaderBytes
		}
		w.Header().Set("X-Filler", strings.Repeat("a", size))
	}))
	defer server.Close()

	clientConfig := NewDefaultClientConfig()
	client, err := clientConfig.ToClient(t.Context(), nil, componenttest.NewNopTelemetrySettings())
	require.NoError(t, err)

	resp, err := client.Get(server.URL + "/small")
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	_, err = client.Get(server.URL + "/large") //nolint:bodyclose // no response is returned
	require.ErrorContains(t, err, "server response headers exceeded")
}

func TestHTTPTransportOptions(t *testing.T) {
	settings := componenttest.NewNopTelemetrySettings()
	// Disable OTel instrumentation so the *http.Transport object is directly accessible
	settings.MeterProvider = nil
	settings.TracerProvider = nil

	clientConfig := NewDefaultClientConfig()
	clientConfig.MaxConnsPerHost = 100
	clientConfig.Keepalive = configoptional.Some(KeepaliveClientConfig{
		MaxIdleConns:        100,
		IdleConnTimeout:     time.Duration(100),
		MaxIdleConnsPerHost: 100,
	})
	client, err := clientConfig.ToClient(context.Background(), nil, settings)
	require.NoError(t, err)
	transport, ok := client.Transport.(*http.Transport)
	require.True(t, ok, "client.Transport is not an *http.Transport")
	require.Equal(t, 100, transport.MaxIdleConns)
	require.Equal(t, time.Duration(100), transport.IdleConnTimeout)
	require.Equal(t, 100, transport.MaxConnsPerHost)
	require.Equal(t, 100, transport.MaxIdleConnsPerHost)

	clientConfig = NewDefaultClientConfig()
	clientConfig.Keepalive = configoptional.Some(KeepaliveClientConfig{
		MaxIdleConns:        0,
		IdleConnTimeout:     time.Duration(0),
		MaxIdleConnsPerHost: 0,
	})
	clientConfig.MaxConnsPerHost = 0
	client, err = clientConfig.ToClient(context.Background(), nil, settings)
	require.NoError(t, err)
	transport, ok = client.Transport.(*http.Transport)
	require.True(t, ok, "client.Transport is not an *http.Transport")
	require.Equal(t, 0, transport.MaxIdleConns)
	require.Equal(t, time.Duration(0), transport.IdleConnTimeout)
	require.Equal(t, 0, transport.MaxConnsPerHost)
	require.Equal(t, 0, transport.MaxIdleConnsPerHost)
	require.Equal(t, int64(http.DefaultMaxHeaderBytes), transport.MaxResponseHeaderBytes)
}

func TestContextWithClient(t *testing.T) {
	testCases := []struct {
		name       string
		input      *http.Request
		doMetadata bool
		expected   client.Info
	}{
		{
			name:     "request without client IP or headers",
			input:    &http.Request{},
			expected: client.Info{},
		},
		{
			name: "request with client IP",
			input: &http.Request{
				RemoteAddr: "1.2.3.4:55443",
			},
			expected: client.Info{
				Addr: &net.IPAddr{
					IP: net.IPv4(1, 2, 3, 4),
				},
			},
		},
		{
			name: "request with client headers, no metadata processing",
			input: &http.Request{
				Header: map[string][]string{"x-tt-header": {"tt-value"}},
			},
			doMetadata: false,
			expected:   client.Info{},
		},
		{
			name: "request with client headers",
			input: &http.Request{
				Header: map[string][]string{"x-tt-header": {"tt-value"}},
			},
			doMetadata: true,
			expected: client.Info{
				Metadata: client.NewMetadata(map[string][]string{"x-tt-header": {"tt-value"}}),
			},
		},
		{
			name: "request with Host and client headers",
			input: &http.Request{
				Header: map[string][]string{"x-tt-header": {"tt-value"}},
				Host:   "localhost:55443",
			},
			doMetadata: true,
			expected: client.Info{
				Metadata: client.NewMetadata(map[string][]string{"x-tt-header": {"tt-value"}, "Host": {"localhost:55443"}}),
			},
		},
	}
	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			ctx := contextWithClient(tt.input, tt.doMetadata)
			assert.Equal(t, tt.expected, client.FromContext(ctx))
		})
	}
}

// TestUnmarshalYAMLWithMiddlewares tests that the "middlewares" field is correctly
// parsed from YAML configurations (fixing the bug where "middleware" was used instead)
func TestClientUnmarshalYAMLWithMiddlewares(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "middlewares.yaml"))
	require.NoError(t, err)

	// Test client configuration
	var clientConfig ClientConfig
	clientSub, err := cm.Sub("client")
	require.NoError(t, err)
	require.NoError(t, clientSub.Unmarshal(&clientConfig))

	// Validate the client configuration using reflection-based validation
	require.NoError(t, confmap.Validate(&clientConfig), "Client configuration should be valid")

	assert.Equal(t, "http://localhost:4318/v1/traces", clientConfig.Endpoint)
	require.Len(t, clientConfig.Middlewares, 2)
	assert.Equal(t, component.MustNewID("fancy_middleware"), clientConfig.Middlewares[0].ID)
	assert.Equal(t, component.MustNewID("careful_middleware"), clientConfig.Middlewares[1].ID)
}

// TestUnmarshalYAMLComprehensiveConfig tests the complete configuration example
// to ensure all fields including middlewares are parsed correctly
func TestClientUnmarshalYAMLComprehensiveConfig(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config.yaml"))
	require.NoError(t, err)

	// Test client configuration
	var clientConfig ClientConfig
	clientSub, err := cm.Sub("client")
	require.NoError(t, err)
	require.NoError(t, clientSub.Unmarshal(&clientConfig))

	// Validate the client configuration using reflection-based validation
	require.NoError(t, confmap.Validate(&clientConfig), "Client configuration should be valid")

	// Verify basic fields
	assert.Equal(t, "http://example.com:4318/v1/traces", clientConfig.Endpoint)
	assert.Equal(t, "http://proxy.example.com:8080", clientConfig.ProxyURL)
	assert.Equal(t, 30*time.Second, clientConfig.Timeout)
	assert.Equal(t, 4096, clientConfig.ReadBufferSize)
	assert.Equal(t, 4096, clientConfig.WriteBufferSize)
	assert.Equal(t, configcompression.TypeGzip, clientConfig.Compression)

	// Verify TLS configuration
	assert.False(t, clientConfig.TLS.Insecure)
	assert.Equal(t, "/path/to/client.crt", clientConfig.TLS.CertFile)
	assert.Equal(t, "/path/to/client.key", clientConfig.TLS.KeyFile)
	assert.Equal(t, "/path/to/ca.crt", clientConfig.TLS.CAFile)
	assert.Equal(t, "example.com", clientConfig.TLS.ServerName)

	// Verify headers
	expectedHeaders := configopaque.MapList{
		{Name: "User-Agent", Value: "OpenTelemetry-Collector/1.0"},
		{Name: "X-Custom-Header", Value: "custom-value"},
	}
	assert.Equal(t, expectedHeaders, clientConfig.Headers)

	// Verify middlewares
	require.Len(t, clientConfig.Middlewares, 2)
	assert.Equal(t, component.MustNewID("middleware1"), clientConfig.Middlewares[0].ID)
	assert.Equal(t, component.MustNewID("middleware2"), clientConfig.Middlewares[1].ID)
}

// TestMiddlewaresFieldCompatibility tests that the new "middlewares" field name
// is used instead of the old "middleware" name, ensuring the bug is fixed
func TestClientMiddlewaresFieldCompatibility(t *testing.T) {
	// Test that we can create a config with middlewares using the new field name
	clientConfig := ClientConfig{
		Endpoint: "http://localhost:4318",
		Middlewares: []configmiddleware.Config{
			{ID: component.MustNewID("test_middleware")},
		},
	}
	assert.Equal(t, "http://localhost:4318", clientConfig.Endpoint)
	assert.Len(t, clientConfig.Middlewares, 1)
	assert.Equal(t, component.MustNewID("test_middleware"), clientConfig.Middlewares[0].ID)
}

func TestClientMaxResponseBodySize(t *testing.T) {
	const limit = 16
	full := strings.Repeat("a", limit)
	tests := []struct {
		name           string
		body           string
		chunked        bool
		maxBodyHandler string
		wantBody       string
		wantErr        bool
	}{
		{name: "under limit", body: full[:limit-1], wantBody: full[:limit-1]},
		{name: "at limit", body: full, wantBody: full},
		{name: "over limit truncates", body: full + "a", wantBody: full},
		{name: "over limit truncates chunked", body: strings.Repeat("a", 4*limit), chunked: true, wantBody: full},
		{name: "empty"},
		{name: "error mode under limit", body: full[:limit-1], maxBodyHandler: "error", wantBody: full[:limit-1]},
		{name: "error mode at limit", body: full, maxBodyHandler: "error", wantBody: full},
		{name: "error mode over limit", body: full + "a", maxBodyHandler: "error", wantErr: true},
		{name: "error mode over limit chunked", body: strings.Repeat("a", 4*limit), chunked: true, maxBodyHandler: "error", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.chunked {
					w.(http.Flusher).Flush()
				}
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			cc := NewDefaultClientConfig()
			cc.Endpoint = srv.URL
			cc.ResponseBody.GetOrInsertDefault().MaxSize = limit
			cc.ResponseBody.GetOrInsertDefault().MaxSizeHandler = tt.maxBodyHandler
			client, err := cc.ToClient(context.Background(), nil, componenttest.NewNopTelemetrySettings())
			require.NoError(t, err)

			resp, err := client.Get(srv.URL)
			require.NoError(t, err)
			defer resp.Body.Close()
			got, err := io.ReadAll(resp.Body)
			if tt.wantErr {
				var sizeErr *MaxResponseBodySizeError
				require.ErrorAs(t, err, &sizeErr)
				assert.Equal(t, int64(limit), sizeErr.Limit)
				assert.LessOrEqual(t, len(got), limit)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantBody, string(got))
		})
	}
}

// errReader returns the configured data and then err on the same call.
type errReader struct {
	data  string
	err   error
	calls int
}

func (r *errReader) Read(p []byte) (int, error) {
	r.calls++
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, r.err
}

func (*errReader) Close() error { return nil }

func TestErrorOnMaxReadCloser(t *testing.T) {
	t.Run("empty buffer does not read from the body", func(t *testing.T) {
		rc := &errReader{data: "abc"}
		e := &errorOnMaxReadCloser{rc: rc, remaining: 10, maxSize: 10}

		n, err := e.Read(nil)
		require.NoError(t, err)
		assert.Zero(t, n)
		n, err = e.Read([]byte{})
		require.NoError(t, err)
		assert.Zero(t, n)

		assert.Zero(t, rc.calls)
		assert.Equal(t, int64(10), e.remaining)
	})

	t.Run("empty buffer after limit exceeded returns the sticky error", func(t *testing.T) {
		e := &errorOnMaxReadCloser{rc: io.NopCloser(strings.NewReader("0123456789")), remaining: 4, maxSize: 4}

		buf := make([]byte, 16)
		n, err := e.Read(buf)
		assert.Equal(t, 4, n)
		var sizeErr *MaxResponseBodySizeError
		require.ErrorAs(t, err, &sizeErr)
		assert.Equal(t, int64(4), sizeErr.Limit)

		n, err = e.Read(nil)
		assert.Zero(t, n)
		require.ErrorAs(t, err, &sizeErr)
	})

	t.Run("body error within the limit is propagated", func(t *testing.T) {
		rc := &errReader{data: "abc", err: io.ErrUnexpectedEOF}
		e := &errorOnMaxReadCloser{rc: rc, remaining: 10, maxSize: 10}

		buf := make([]byte, 16)
		n, err := e.Read(buf)
		assert.Equal(t, 3, n)
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
		var sizeErr *MaxResponseBodySizeError
		assert.NotErrorAs(t, err, &sizeErr)
		assert.Equal(t, int64(7), e.remaining)
	})

	t.Run("body error without data is propagated", func(t *testing.T) {
		rc := &errReader{err: errors.New("boom")}
		e := &errorOnMaxReadCloser{rc: rc, remaining: 10, maxSize: 10}

		n, err := e.Read(make([]byte, 8))
		assert.Zero(t, n)
		require.EqualError(t, err, "boom")
		assert.Equal(t, int64(10), e.remaining)
	})

	t.Run("body error is not sticky, a later read still reaches the body", func(t *testing.T) {
		rc := &errReader{data: "ab", err: io.EOF}
		e := &errorOnMaxReadCloser{rc: rc, remaining: 10, maxSize: 10}

		_, err := e.Read(make([]byte, 8))
		require.ErrorIs(t, err, io.EOF)
		_, err = e.Read(make([]byte, 8))
		require.ErrorIs(t, err, io.EOF)
		assert.Equal(t, 2, rc.calls)
	})
}

// TestClientMaxResponseBodySizeRoundTripperCondition covers both operands of the
// `ResponseBody.HasValue() && ResponseBody.Get().MaxSize > 0` condition in ToClient.
// The limiting round tripper is only observable through its effect on the body.
func TestClientMaxResponseBodySizeRoundTripperCondition(t *testing.T) {
	const (
		limit    = 16
		bodySize = 4 * limit
	)
	tests := []struct {
		name         string
		responseBody configoptional.Optional[ResponseBody]
		wantLen      int
		wantErr      bool
	}{
		{
			name:         "value set and max_size > 0 limits the body",
			responseBody: configoptional.Some(ResponseBody{MaxSize: limit, MaxSizeHandler: "truncate"}),
			wantLen:      limit,
		},
		{
			name:         "value set and max_size > 0 honors the error handler",
			responseBody: configoptional.Some(ResponseBody{MaxSize: limit, MaxSizeHandler: "error"}),
			wantLen:      limit,
			wantErr:      true,
		},
		{
			name:         "value set but max_size is zero is unlimited",
			responseBody: configoptional.Some(ResponseBody{MaxSize: 0, MaxSizeHandler: "truncate"}),
			wantLen:      bodySize,
		},
		{
			name:         "value set but max_size is negative is unlimited",
			responseBody: configoptional.Some(ResponseBody{MaxSize: -1, MaxSizeHandler: "truncate"}),
			wantLen:      bodySize,
		},
		{
			name:         "value not set is unlimited",
			responseBody: configoptional.None[ResponseBody](),
			wantLen:      bodySize,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, strings.Repeat("a", bodySize))
			}))
			defer srv.Close()

			cc := NewDefaultClientConfig()
			cc.Endpoint = srv.URL
			cc.ResponseBody = tt.responseBody
			client, err := cc.ToClient(context.Background(), nil, componenttest.NewNopTelemetrySettings())
			require.NoError(t, err)

			resp, err := client.Get(srv.URL)
			require.NoError(t, err)
			defer resp.Body.Close()
			got, err := io.ReadAll(resp.Body)
			if tt.wantErr {
				var sizeErr *MaxResponseBodySizeError
				require.ErrorAs(t, err, &sizeErr)
			} else {
				require.NoError(t, err)
			}
			assert.Len(t, got, tt.wantLen)
		})
	}
}

func TestClientMaxResponseBodySizeDefault(t *testing.T) {
	assert.False(t, NewDefaultClientConfig().ResponseBody.HasValue())
	assert.Equal(t, int64(0), NewDefaultResponseBody().MaxSize)
	assert.Equal(t, "truncate", NewDefaultResponseBody().MaxSizeHandler)
}

func TestClientMaxResponseBodySizeUnlimitedByDefault(t *testing.T) {
	body := strings.Repeat("a", 1<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	cc := NewDefaultClientConfig()
	cc.Endpoint = srv.URL
	client, err := cc.ToClient(context.Background(), nil, componenttest.NewNopTelemetrySettings())
	require.NoError(t, err)
	resp, err := client.Get(srv.URL)
	require.NoError(t, err)
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Len(t, got, len(body))
}

func TestMaxResponseBodySizeBypassedByMiddleware(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("a", 1024))
	}))
	defer srv.Close()

	var read int64
	id := component.MustNewID("read")
	mw := &testClientMiddleware{
		Extension: extensionmiddlewaretest.NewNop(),
		GetHTTPRoundTripperFunc: func(context.Context) (extensionmiddleware.WrapHTTPRoundTripperFunc, error) {
			return func(_ context.Context, next http.RoundTripper) (http.RoundTripper, error) {
				return extensionmiddlewaretest.RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
					resp, err := next.RoundTrip(req)
					require.NoError(t, err)
					read, _ = io.Copy(io.Discard, resp.Body)
					return resp, nil
				}), nil
			}, nil
		},
	}

	cc := NewDefaultClientConfig()
	cc.ResponseBody.GetOrInsertDefault().MaxSize = 16
	cc.Middlewares = []configmiddleware.Config{{ID: id}}
	client, err := cc.ToClient(context.Background(), map[component.ID]component.Component{id: mw}, componenttest.NewNopTelemetrySettings())
	require.NoError(t, err)

	resp, err := client.Get(srv.URL)
	require.NoError(t, err)
	resp.Body.Close()
	require.LessOrEqual(t, read, int64(16))
}
