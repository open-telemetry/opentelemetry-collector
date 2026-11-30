// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package configgrpc

import (
	"context"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configmiddleware"
	"go.opentelemetry.io/collector/config/confignet"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configtls"
	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/pdata/ptrace/ptraceotlp"
)

func TestClientDSCPWithDialerMiddleware(t *testing.T) {
	require.NoError(t, featuregate.GlobalRegistry().Set("pkg.configmiddleware.CustomTCPRouting", true))
	t.Cleanup(func() {
		require.NoError(t, featuregate.GlobalRegistry().Set("pkg.configmiddleware.CustomTCPRouting", false))
	})

	run := func(t *testing.T, opaque bool) (called bool, tos int, err error) {
		ts := &grpcTraceServer{}
		server, addr := ts.startTestServer(t, configoptional.Some(ServerConfig{
			NetAddr: confignet.AddrConfig{Endpoint: "localhost:0", Transport: confignet.TransportTypeTCP},
		}))
		defer server.Stop()

		var captured net.Conn
		id := component.MustNewID("dialer")
		exts := map[component.ID]component.Component{id: newTestDialerExtension(func(ctx context.Context, n, a string) (net.Conn, error) {
			called = true
			c, derr := (&net.Dialer{}).DialContext(ctx, n, a)
			captured = c
			if opaque && derr == nil {
				return struct{ net.Conn }{c}, nil
			}
			return c, derr
		})}
		cc := ClientConfig{
			Endpoint:         addr,
			TLS:              configtls.ClientConfig{Insecure: true},
			DSCP:             46,
			DialerMiddleware: configoptional.Some(configmiddleware.Config{ID: id}),
		}
		require.NoError(t, cc.Validate())
		conn, cerr := cc.ToClientConn(context.Background(), exts, componenttest.NewNopTelemetrySettings())
		require.NoError(t, cerr)
		defer conn.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, err = ptraceotlp.NewGRPCClient(conn).Export(ctx, ptraceotlp.NewExportRequest(), grpc.WaitForReady(true))
		if captured != nil {
			if raw, rerr := captured.(syscall.Conn).SyscallConn(); rerr == nil {
				_ = raw.Control(func(fd uintptr) { tos, _ = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_TOS) })
			}
		}
		return called, tos, err
	}

	t.Run("middleware_dialer_used_and_socket_marked", func(t *testing.T) {
		called, tos, err := run(t, false)
		require.NoError(t, err)
		assert.True(t, called, "middleware dialer must still be used")
		assert.Equal(t, 46<<2, tos)
	})

	t.Run("unmarkable_connection_fails_loudly", func(t *testing.T) {
		called, _, err := run(t, true)
		assert.True(t, called)
		assert.Error(t, err, "request must fail rather than silently skip DSCP")
	})
}
