// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package h2cextension

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/confighttp"
	"go.opentelemetry.io/collector/config/configmiddleware"
	"go.opentelemetry.io/collector/extension/extensionmiddleware"
	"go.opentelemetry.io/collector/extension/extensiontest"
)

var h2cID = component.MustNewID("h2c")

func newExtension(t *testing.T) (component.Config, component.Component) {
	t.Helper()
	factory := NewFactory()
	cfg := factory.CreateDefaultConfig()
	ext, err := factory.Create(t.Context(), extensiontest.NewNopSettings(factory.Type()), cfg)
	require.NoError(t, err)
	return cfg, ext
}

// Config validation reads the declared protocols and confighttp reads the
// runtime protocols, so they must agree for validation to catch TLS conflicts.
func TestDeclaredProtocolsMatchRuntimeProtocols(t *testing.T) {
	cfg, ext := newExtension(t)

	declared := cfg.(extensionmiddleware.HTTPServerProtocolConfig).RequiredHTTPServerProtocols()
	runtime, err := ext.(extensionmiddleware.HTTPServerProtocols).GetHTTPServerProtocols(t.Context())
	require.NoError(t, err)

	assert.Equal(t, declared, runtime)
	assert.True(t, runtime.UnencryptedHTTP2())
}

func TestGetHTTPHandlerReturnsHandlerUnchanged(t *testing.T) {
	_, ext := newExtension(t)

	wrap, err := ext.(extensionmiddleware.HTTPServer).GetHTTPHandler(t.Context())
	require.NoError(t, err)
	next := http.NotFoundHandler()
	got, err := wrap(t.Context(), next)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	got.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestConfighttpServesHTTP1AndPriorKnowledge(t *testing.T) {
	addr := startServer(t)

	tests := []struct {
		name      string
		protocols func(*http.Protocols)
		wantMajor int
	}{
		{name: "http1", protocols: func(p *http.Protocols) { p.SetHTTP1(true) }, wantMajor: 1},
		{name: "h2c", protocols: func(p *http.Protocols) { p.SetUnencryptedHTTP2(true) }, wantMajor: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var p http.Protocols
			tt.protocols(&p)
			transport := &http.Transport{Protocols: &p}
			t.Cleanup(transport.CloseIdleConnections)

			httpClient := &http.Client{Transport: transport, Timeout: 5 * time.Second}
			resp, err := httpClient.Get("http://" + addr)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			assert.Equal(t, http.StatusNoContent, resp.StatusCode)
			assert.Equal(t, tt.wantMajor, resp.ProtoMajor)
		})
	}
}

// The HTTP/1.1 Upgrade to h2c is not supported by net/http, so the request is
// served as HTTP/1.1 even with the extension enabled.
func TestConfighttpUpgradeServedAsHTTP1(t *testing.T) {
	addr := startServer(t)

	conn, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, conn.SetDeadline(time.Now().Add(5*time.Second)))
	_, err = conn.Write([]byte("GET / HTTP/1.1\r\nHost: " + addr + "\r\n" +
		"Connection: Upgrade, HTTP2-Settings\r\nUpgrade: h2c\r\nHTTP2-Settings: AAMAAABkAARAAAAAAAIAAAAA\r\n\r\n"))
	require.NoError(t, err)

	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, "HTTP/1.1", resp.Proto)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
}

// startServer serves a confighttp server with the h2c extension as its only
// middleware and returns the listener address.
func startServer(t *testing.T) string {
	t.Helper()

	_, ext := newExtension(t)
	cfg := confighttp.NewDefaultServerConfig()
	cfg.NetAddr.Endpoint = "127.0.0.1:0"
	cfg.Middlewares = []configmiddleware.Config{{ID: h2cID}}
	ln, err := cfg.ToListener(t.Context())
	require.NoError(t, err)
	srv, err := cfg.ToServer(t.Context(), map[component.ID]component.Component{h2cID: ext}, componenttest.NewNopTelemetrySettings(),
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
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
	return ln.Addr().String()
}
