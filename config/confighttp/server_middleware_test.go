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
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/client"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configauth"
	"go.opentelemetry.io/collector/config/configmiddleware"
	"go.opentelemetry.io/collector/config/confignet"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configtls"
	"go.opentelemetry.io/collector/extension"
	"go.opentelemetry.io/collector/extension/extensionmiddleware"
	"go.opentelemetry.io/collector/extension/extensionmiddleware/extensionmiddlewaretest"
)

// testServerMiddleware is a test implementation of configmiddleware.Config
type testServerMiddleware struct {
	extension.Extension
	extensionmiddleware.GetHTTPHandlerFunc
}

func newTestServerMiddleware(name string) component.Component {
	return &testServerMiddleware{
		Extension: extensionmiddlewaretest.NewNop(),
		GetHTTPHandlerFunc: func(_ context.Context) (extensionmiddleware.WrapHTTPHandlerFunc, error) {
			return func(_ context.Context, handler http.Handler) (http.Handler, error) {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					// Append middleware name to the URL path
					r.URL.Path += name + "/"

					// Call the next handler in the chain
					handler.ServeHTTP(w, r)

					// Add middleware name to the response
					_, _ = w.Write([]byte("\r\nserved by " + name))
				}), nil
			}, nil
		},
	}
}

func newTestServerConfig(name string) configmiddleware.Config {
	return configmiddleware.Config{
		ID: component.MustNewID(name),
	}
}

// testServerProtocolsMiddleware adds HTTPServerProtocols to a test middleware.
type testServerProtocolsMiddleware struct {
	component.Component
	extensionmiddleware.GetHTTPServerProtocolsFunc
}

func (m *testServerProtocolsMiddleware) GetHTTPHandler(ctx context.Context) (extensionmiddleware.WrapHTTPHandlerFunc, error) {
	return m.Component.(extensionmiddleware.HTTPServer).GetHTTPHandler(ctx)
}

func TestServerMiddleware(t *testing.T) {
	// Register two test extensions
	extensions := map[component.ID]component.Component{
		component.MustNewID("test1"): newTestServerMiddleware("test1"),
		component.MustNewID("test2"): newTestServerMiddleware("test2"),
	}

	// Test with different middleware configurations
	testCases := []struct {
		name           string
		middlewares    []configmiddleware.Config
		expectedOutput string
	}{
		{
			name:           "no_middlewares",
			middlewares:    nil,
			expectedOutput: "OK{/}",
		},
		{
			name: "single_middleware",
			middlewares: []configmiddleware.Config{
				newTestServerConfig("test1"),
			},
			expectedOutput: "OK{/test1/}\r\nserved by test1",
		},
		{
			name: "multiple_middlewares",
			middlewares: []configmiddleware.Config{
				newTestServerConfig("test1"),
				newTestServerConfig("test2"),
			},
			expectedOutput: "OK{/test1/test2/}\r\nserved by test2\r\nserved by test1",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Create server config with the test middlewares
			cfg := ServerConfig{
				NetAddr: confignet.AddrConfig{
					Endpoint:  "localhost:0",
					Transport: confignet.TransportTypeTCP,
				},
				Middlewares: tc.middlewares,
			}

			// Create a test handler that responds with the request path
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("OK{" + r.URL.Path + "}")) // #nosec G705
			})

			// Create the server
			srv, err := cfg.ToServer(
				context.Background(),
				extensions,
				componenttest.NewNopTelemetrySettings(),
				handler,
			)
			require.NoError(t, err)

			// Create a test request
			req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)

			// Create a response recorder
			rec := httptest.NewRecorder()

			// Serve the request
			srv.Handler.ServeHTTP(rec, req)

			// Get the response
			resp := rec.Result()
			defer resp.Body.Close()

			// Check the response
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)

			assert.Equal(t, tc.expectedOutput, string(body))
		})
	}
}

// newH2CTestMiddleware returns a pass-through middleware that requests
// unencrypted HTTP/2, like the h2c extension.
func newH2CTestMiddleware() component.Component {
	return &testServerProtocolsMiddleware{
		Component: &testServerMiddleware{Extension: extensionmiddlewaretest.NewNop()},
		GetHTTPServerProtocolsFunc: func(context.Context) (http.Protocols, error) {
			var p http.Protocols
			p.SetUnencryptedHTTP2(true)
			return p, nil
		},
	}
}

func TestServerMiddlewareProtocols(t *testing.T) {
	extensions := map[component.ID]component.Component{
		component.MustNewID("plain"): newTestServerMiddleware("plain"),
		component.MustNewID("h2c"):   newH2CTestMiddleware(),
		component.MustNewID("defaults"): &testServerProtocolsMiddleware{
			Component: newTestServerMiddleware("defaults"),
			GetHTTPServerProtocolsFunc: func(context.Context) (http.Protocols, error) {
				var p http.Protocols
				p.SetHTTP1(true)
				p.SetHTTP2(true)
				return p, nil
			},
		},
		component.MustNewID("broken"): &testServerProtocolsMiddleware{
			Component: newTestServerMiddleware("broken"),
			GetHTTPServerProtocolsFunc: func(context.Context) (http.Protocols, error) {
				return http.Protocols{}, errors.New("protocols error")
			},
		},
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	start := func(t *testing.T, middlewares ...string) (*http.Server, string) {
		t.Helper()
		var mws []configmiddleware.Config
		for _, name := range middlewares {
			mws = append(mws, newTestServerConfig(name))
		}
		srv, addr, _ := startMiddlewareTestServer(t, extensions, func(cfg *ServerConfig) {
			cfg.Middlewares = mws
		}, handler)
		return srv, addr
	}
	// get returns the HTTP major version the client negotiated.
	get := func(addr string, protocols func(*http.Protocols)) (int, error) {
		var p http.Protocols
		protocols(&p)
		client := &http.Client{Transport: &http.Transport{Protocols: &p}, Timeout: 5 * time.Second}
		defer client.CloseIdleConnections()
		resp, err := client.Get("http://" + addr)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		return resp.ProtoMajor, nil
	}
	http1 := func(p *http.Protocols) { p.SetHTTP1(true) }
	h2c := func(p *http.Protocols) { p.SetUnencryptedHTTP2(true) }

	t.Run("unchanged_without_request", func(t *testing.T) {
		srv, addr := start(t, "plain")
		assert.Nil(t, srv.Protocols)
		_, err := get(addr, h2c)
		require.Error(t, err)
	})

	t.Run("unchanged_when_requesting_defaults", func(t *testing.T) {
		srv, addr := start(t, "defaults")
		assert.Nil(t, srv.Protocols)
		_, err := get(addr, h2c)
		require.Error(t, err)
	})

	t.Run("adds_requested_protocols", func(t *testing.T) {
		srv, addr := start(t, "plain", "h2c")
		require.NotNil(t, srv.Protocols)
		assert.True(t, srv.Protocols.HTTP1())
		assert.True(t, srv.Protocols.HTTP2())
		assert.True(t, srv.Protocols.UnencryptedHTTP2())

		major, err := get(addr, h2c)
		require.NoError(t, err)
		assert.Equal(t, 2, major)

		major, err = get(addr, http1)
		require.NoError(t, err)
		assert.Equal(t, 1, major)
	})

	t.Run("tls_rejects_cleartext_requirement", func(t *testing.T) {
		id := component.MustNewIDWithName("protocols", "proxy")
		cfg := ServerConfig{
			TLS:         configoptional.Some(configtls.ServerConfig{}),
			Middlewares: []configmiddleware.Config{{ID: id}},
		}
		srv, err := cfg.ToServer(t.Context(), map[component.ID]component.Component{id: extensions[component.MustNewID("h2c")]}, componenttest.NewNopTelemetrySettings(), handler)
		require.Nil(t, srv)
		require.EqualError(t, err, `middlewares::0::id: middleware "protocols/proxy" requests unencrypted HTTP/2, but this listener requires TLS`)
	})

	t.Run("returns_error", func(t *testing.T) {
		cfg := ServerConfig{Middlewares: []configmiddleware.Config{newTestServerConfig("plain"), newTestServerConfig("broken")}}
		_, err := cfg.ToServer(t.Context(), extensions, componenttest.NewNopTelemetrySettings(), handler)
		require.EqualError(t, err, `middlewares::1::id: middleware "broken": protocols error`)
	})
}

// startMiddlewareTestServer serves handler on a loopback listener after configure
// sets middlewares and other server settings. It returns the server, its address,
// and a channel closed when Serve returns.
func startMiddlewareTestServer(t *testing.T, extensions map[component.ID]component.Component, configure func(*ServerConfig), handler http.Handler) (*http.Server, string, <-chan struct{}) {
	t.Helper()
	cfg := ServerConfig{
		NetAddr: confignet.AddrConfig{
			Endpoint:  "localhost:0",
			Transport: confignet.TransportTypeTCP,
		},
	}
	configure(&cfg)
	srv, err := cfg.ToServer(t.Context(), extensions, componenttest.NewNopTelemetrySettings(), handler)
	require.NoError(t, err)
	ln, err := cfg.ToListener(t.Context())
	require.NoError(t, err)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ln)
	}()
	t.Cleanup(func() {
		require.NoError(t, srv.Close())
		<-done
	})
	return srv, ln.Addr().String(), done
}

// newH2CClient returns a client that speaks HTTP/2 with prior knowledge.
func newH2CClient(t *testing.T) *http.Client {
	t.Helper()
	var p http.Protocols
	p.SetUnencryptedHTTP2(true)
	transport := &http.Transport{Protocols: &p}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}
}

type subjectAuthData string

func (subjectAuthData) GetAttributeNames() []string { return []string{"subject"} }

func (s subjectAuthData) GetAttribute(name string) any {
	if name == "subject" {
		return string(s)
	}
	return nil
}

// h2c multiplexes requests as streams on one connection, so each stream must
// be authenticated and carry its own client info.
func TestServerMiddlewareH2CAuthenticatesEachStream(t *testing.T) {
	authID := component.MustNewID("auth")
	h2cID := component.MustNewID("h2c")
	extensions := map[component.ID]component.Component{
		h2cID: newH2CTestMiddleware(),
		authID: newMockAuthServer(func(ctx context.Context, sources map[string][]string) (context.Context, error) {
			subject, ok := strings.CutPrefix(http.Header(sources).Get("Authorization"), "Bearer ")
			if !ok || subject == "" {
				return ctx, errors.New("missing bearer token")
			}
			info := client.FromContext(ctx)
			info.Auth = subjectAuthData(subject)
			return client.NewContext(ctx, info), nil
		}),
	}
	_, addr, _ := startMiddlewareTestServer(t, extensions, func(cfg *ServerConfig) {
		cfg.Middlewares = []configmiddleware.Config{{ID: h2cID}}
		cfg.Auth = configoptional.Some(AuthConfig{Config: configauth.Config{AuthenticatorID: authID}})
	}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := client.FromContext(r.Context())
		if info.Addr == nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		subject, ok := info.Auth.GetAttribute("subject").(string)
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("X-Subject", subject)
		w.WriteHeader(http.StatusNoContent)
	}))

	httpClient := newH2CClient(t)
	conns := map[net.Conn]struct{}{}
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { conns[info.Conn] = struct{}{} }}
	// requests run in order on one shared h2c connection.
	requests := []struct {
		authorization string
		wantStatus    int
		wantSubject   string
	}{
		{authorization: "Bearer alice", wantStatus: http.StatusNoContent, wantSubject: "alice"},
		{wantStatus: http.StatusUnauthorized},
		{authorization: "Bearer bob", wantStatus: http.StatusNoContent, wantSubject: "bob"},
	}
	for _, tt := range requests {
		ctx := httptrace.WithClientTrace(t.Context(), trace)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr, http.NoBody)
		require.NoError(t, err)
		if tt.authorization != "" {
			req.Header.Set("Authorization", tt.authorization)
		}
		resp, err := httpClient.Do(req)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		assert.Equal(t, 2, resp.ProtoMajor)
		assert.Equal(t, tt.wantStatus, resp.StatusCode, tt.authorization)
		assert.Equal(t, tt.wantSubject, resp.Header.Get("X-Subject"), tt.authorization)
	}
	assert.Len(t, conns, 1, "all streams must share one h2c connection")
}

// Shutdown must wait for in-flight h2c streams before it returns.
func TestServerMiddlewareH2CShutdownDrainsStreams(t *testing.T) {
	h2cID := component.MustNewID("h2c")
	var entries atomic.Int64
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseHandler := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseHandler)
	srv, addr, serveDone := startMiddlewareTestServer(t, map[component.ID]component.Component{h2cID: newH2CTestMiddleware()},
		func(cfg *ServerConfig) { cfg.Middlewares = []configmiddleware.Config{{ID: h2cID}} },
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if entries.Add(1) == 1 {
				close(started)
			}
			<-release
			w.WriteHeader(http.StatusNoContent)
		}))

	type result struct {
		resp *http.Response
		err  error
	}
	httpClient := newH2CClient(t)
	inFlight := make(chan result, 1)
	go func() {
		resp, err := httpClient.Get("http://" + addr)
		if err == nil {
			err = resp.Body.Close()
		}
		inFlight <- result{resp: resp, err: err}
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the stream never reached the handler")
	}

	shutdown := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		shutdown <- srv.Shutdown(ctx)
	}()
	select {
	case <-serveDone:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "shutdown never closed the listener")
	}
	assert.Never(t, func() bool { return len(shutdown) > 0 }, 100*time.Millisecond, 10*time.Millisecond,
		"shutdown must wait for the in-flight stream")

	// GOAWAY is sent asynchronously, so a late stream on the existing
	// connection could race it. A new client needs a new connection, so this
	// proves the listener stops accepting, not how the server treats a late
	// stream. The timeout keeps a regression from hanging.
	lateCtx, lateCancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer lateCancel()
	req, err := http.NewRequestWithContext(lateCtx, http.MethodGet, "http://"+addr, http.NoBody)
	require.NoError(t, err)
	resp, err := newH2CClient(t).Do(req)
	if err == nil {
		require.NoError(t, resp.Body.Close())
	}
	require.Error(t, err, "new requests must fail after shutdown starts")
	require.Equal(t, int64(1), entries.Load(), "a new request reached the handler after shutdown started")
	require.NotErrorIs(t, err, context.DeadlineExceeded, "the late request must fail because of shutdown, not the timeout")

	releaseHandler()
	var res result
	select {
	case res = <-inFlight:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the in-flight stream never completed")
	}
	require.NoError(t, res.err)
	assert.Equal(t, 2, res.resp.ProtoMajor)
	assert.Equal(t, http.StatusNoContent, res.resp.StatusCode)
	select {
	case err := <-shutdown:
		require.NoError(t, err)
	case <-time.After(15 * time.Second):
		require.FailNow(t, "shutdown never returned")
	}
}

func TestServerMiddlewareErrors(t *testing.T) {
	// Create a basic handler for testing
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("OK"))
	})

	// Test cases for HTTP server middleware errors
	httpTests := []struct {
		name       string
		extensions map[component.ID]component.Component
		config     ServerConfig
		errText    string
	}{
		{
			name:       "extension_not_found",
			extensions: map[component.ID]component.Component{},
			config: ServerConfig{
				NetAddr: confignet.AddrConfig{
					Endpoint:  "localhost:0",
					Transport: confignet.TransportTypeTCP,
				},
				Middlewares: []configmiddleware.Config{
					{
						ID: component.MustNewID("nonexistent"),
					},
				},
			},
			errText: "failed to resolve middleware \"nonexistent\": middleware not found",
		},
		{
			name: "get_http_handler_fails",
			extensions: map[component.ID]component.Component{
				component.MustNewID("errormw"): extensionmiddlewaretest.NewErr(errors.New("http middleware error")),
			},
			config: ServerConfig{
				NetAddr: confignet.AddrConfig{
					Endpoint:  "localhost:0",
					Transport: confignet.TransportTypeTCP,
				},
				Middlewares: []configmiddleware.Config{
					{
						ID: component.MustNewID("errormw"),
					},
				},
			},
			errText: "http middleware error",
		},
	}

	for _, tc := range httpTests {
		t.Run(tc.name, func(t *testing.T) {
			// Trying to create the server should fail
			_, err := tc.config.ToServer(
				context.Background(),
				tc.extensions,
				componenttest.NewNopTelemetrySettings(),
				handler,
			)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.errText)
		})
	}

	// Test cases for gRPC server middleware errors
	grpcTests := []struct {
		name       string
		extensions map[component.ID]component.Component
		config     ServerConfig
		errText    string
	}{
		{
			name:       "grpc_extension_not_found",
			extensions: map[component.ID]component.Component{},
			config: ServerConfig{
				NetAddr: confignet.AddrConfig{
					Endpoint:  "localhost:0",
					Transport: confignet.TransportTypeTCP,
				},
				Middlewares: []configmiddleware.Config{
					{
						ID: component.MustNewID("nonexistent"),
					},
				},
			},
			errText: "failed to resolve middleware \"nonexistent\": middleware not found",
		},
		{
			name: "get_grpc_handler_fails",
			extensions: map[component.ID]component.Component{
				component.MustNewID("errormw"): extensionmiddlewaretest.NewErr(errors.New("grpc middleware error")),
			},
			config: ServerConfig{
				NetAddr: confignet.AddrConfig{
					Endpoint:  "localhost:0",
					Transport: confignet.TransportTypeTCP,
				},
				Middlewares: []configmiddleware.Config{
					{
						ID: component.MustNewID("errormw"),
					},
				},
			},
			errText: "grpc middleware error",
		},
	}

	for _, tc := range grpcTests {
		t.Run(tc.name, func(t *testing.T) {
			// Trying to create the server should fail
			_, err := tc.config.ToServer(
				context.Background(),
				tc.extensions,
				componenttest.NewNopTelemetrySettings(),
				handler,
			)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.errText)
		})
	}
}
