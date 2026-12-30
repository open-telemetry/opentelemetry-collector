// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package confighttp

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/extension"
	"go.opentelemetry.io/collector/extension/extensionmiddleware"
	"go.opentelemetry.io/collector/extension/extensionmiddleware/extensionmiddlewaretest"
	"go.opentelemetry.io/collector/featuregate"
)

// doRequest performs one request and returns the IP_TOS of the client's own socket.
func doRequest(t *testing.T, cc ClientConfig, exts map[component.ID]component.Component) (int, error) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer srv.Close()
	cc.Endpoint = srv.URL

	client, err := cc.ToClient(context.Background(), exts, componenttest.NewNopTelemetrySettings())
	require.NoError(t, err)
	defer client.CloseIdleConnections()

	tos := -1
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		raw, rerr := info.Conn.(syscall.Conn).SyscallConn()
		require.NoError(t, rerr)
		require.NoError(t, raw.Control(func(fd uintptr) {
			tos, _ = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_TOS)
		}))
	}}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(context.Background(), trace), http.MethodGet, srv.URL, http.NoBody)
	require.NoError(t, err)
	resp, err := client.Do(req)
	if err != nil {
		return tos, err
	}
	resp.Body.Close()
	return tos, nil
}

func TestClientDSCPMarksSocket(t *testing.T) {
	for dscp, want := range map[int]int{0: 0, 34: 34 << 2, 46: 46 << 2} {
		tos, err := doRequest(t, ClientConfig{DSCP: dscp}, nil)
		require.NoError(t, err)
		assert.Equal(t, want, tos, "dscp=%d", dscp)
	}
}

func dialerExts(dial extensionmiddleware.DialContextFunc, called *bool) map[component.ID]component.Component {
	return map[component.ID]component.Component{
		component.MustNewID("dialer"): struct {
			extension.Extension
			extensionmiddleware.GetDialerFunc
		}{
			Extension: extensionmiddlewaretest.NewNop(),
			GetDialerFunc: func(context.Context) (extensionmiddleware.DialContextFunc, error) {
				return func(ctx context.Context, network, addr string) (net.Conn, error) {
					*called = true
					return dial(ctx, network, addr)
				}, nil
			},
		},
	}
}

func TestClientDSCPWithDialerMiddleware(t *testing.T) {
	require.NoError(t, featuregate.GlobalRegistry().Set("pkg.configmiddleware.CustomTCPRouting", true))
	t.Cleanup(func() {
		require.NoError(t, featuregate.GlobalRegistry().Set("pkg.configmiddleware.CustomTCPRouting", false))
	})
	cc := ClientConfig{DSCP: 46, DialerMiddleware: configoptional.Some(newTestClientConfig("dialer"))}
	plain := func(ctx context.Context, n, a string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, n, a)
	}

	t.Run("middleware_dialer_used_and_socket_marked", func(t *testing.T) {
		var called bool
		tos, err := doRequest(t, cc, dialerExts(plain, &called))
		require.NoError(t, err)
		assert.True(t, called, "middleware dialer must still be used")
		assert.Equal(t, 46<<2, tos)
	})

	t.Run("without_dscp_middleware_unchanged", func(t *testing.T) {
		var called bool
		noDSCP := cc
		noDSCP.DSCP = 0
		tos, err := doRequest(t, noDSCP, dialerExts(plain, &called))
		require.NoError(t, err)
		assert.True(t, called)
		assert.Equal(t, 0, tos)
	})

	t.Run("unmarkable_connection_fails_loudly", func(t *testing.T) {
		var called bool
		opaque := func(ctx context.Context, n, a string) (net.Conn, error) {
			c, err := plain(ctx, n, a)
			return struct{ net.Conn }{c}, err
		}
		_, err := doRequest(t, cc, dialerExts(opaque, &called))
		assert.ErrorContains(t, err, "does not expose its socket")
	})

	t.Run("middleware_dial_error_returned", func(t *testing.T) {
		var called bool
		failing := func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("middleware dial failed")
		}
		_, err := doRequest(t, cc, dialerExts(failing, &called))
		assert.True(t, called)
		assert.ErrorContains(t, err, "middleware dial failed")
	})
}
