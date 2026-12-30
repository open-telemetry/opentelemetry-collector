// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package configgrpc

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sync"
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

	t.Run("middleware_dial_error_returned", func(t *testing.T) {
		id := component.MustNewID("dialer")
		dialErr := errors.New("middleware dial failed")
		exts := map[component.ID]component.Component{id: newTestDialerExtension(func(context.Context, string, string) (net.Conn, error) {
			return nil, dialErr
		})}
		cc := ClientConfig{
			Endpoint:         "passthrough:///127.0.0.1:1",
			TLS:              configtls.ClientConfig{Insecure: true},
			DSCP:             46,
			DialerMiddleware: configoptional.Some(configmiddleware.Config{ID: id}),
		}
		conn, err := cc.ToClientConn(context.Background(), exts, componenttest.NewNopTelemetrySettings())
		require.NoError(t, err)
		defer conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, err = ptraceotlp.NewGRPCClient(conn).Export(ctx, ptraceotlp.NewExportRequest())
		require.ErrorContains(t, err, dialErr.Error())
	})
}

// connectProxy is a minimal HTTP CONNECT proxy that records the CONNECT targets
// it receives and tunnels each connection to the requested address.
type connectProxy struct {
	addr string
	// upstream, if set, is dialed for every CONNECT instead of the requested
	// host, so targets with names that do not resolve can be proxied.
	upstream string
	mu       sync.Mutex
	seen     []string
	conns    []net.Conn
}

func startConnectProxy(t *testing.T) *connectProxy {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	p := &connectProxy{addr: l.Addr().String()}
	t.Cleanup(func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, c := range p.conns {
			_ = c.Close()
		}
	})
	go func() {
		for {
			c, aerr := l.Accept()
			if aerr != nil {
				return
			}
			go p.handle(c)
		}
	}()
	return p
}

func (p *connectProxy) handle(c net.Conn) {
	defer c.Close()
	req, err := http.ReadRequest(bufio.NewReader(c))
	if err != nil || req.Method != http.MethodConnect {
		return
	}
	dst := req.Host
	if p.upstream != "" {
		dst = p.upstream
	}
	up, err := net.Dial("tcp", dst)
	p.mu.Lock()
	p.seen = append(p.seen, req.Host)
	p.conns = append(p.conns, c)
	if up != nil {
		p.conns = append(p.conns, up)
	}
	p.mu.Unlock()
	if err != nil {
		_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	defer up.Close()
	_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
	// Close both sides as soon as either direction ends.
	go func() { _, _ = io.Copy(up, c); _ = up.Close(); _ = c.Close() }()
	_, _ = io.Copy(c, up)
}

func (p *connectProxy) targets() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.seen...)
}

// useProxy makes proxyFromEnvironment return proxyURL for every target except
// those listed in noProxy.
func useProxy(t *testing.T, proxyURL string, noProxy ...string) {
	u, err := url.Parse(proxyURL)
	require.NoError(t, err)
	orig := proxyFromEnvironment
	proxyFromEnvironment = func(r *http.Request) (*url.URL, error) {
		if slices.Contains(noProxy, r.URL.Host) {
			return nil, nil
		}
		return u, nil
	}
	t.Cleanup(func() { proxyFromEnvironment = orig })
}

// useProxyFunc replaces the environment proxy lookup with fn.
func useProxyFunc(t *testing.T, fn func(*http.Request) (*url.URL, error)) {
	orig := proxyFromEnvironment
	proxyFromEnvironment = fn
	t.Cleanup(func() { proxyFromEnvironment = orig })
}

func mustProxyURL(t *testing.T, addr string) *url.URL {
	u, err := url.Parse("http://" + addr)
	require.NoError(t, err)
	return u
}

func tosOfConn(t *testing.T, c net.Conn) int {
	raw, err := c.(syscall.Conn).SyscallConn()
	require.NoError(t, err)
	var tos int
	require.NoError(t, raw.Control(func(fd uintptr) {
		tos, err = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_TOS)
	}))
	require.NoError(t, err)
	return tos
}

func TestDialWithDSCP_ThroughProxy(t *testing.T) {
	target, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer target.Close()
	go func() {
		for {
			c, aerr := target.Accept()
			if aerr != nil {
				return
			}
			_ = c.Close()
		}
	}()

	t.Run("proxied_socket_marked", func(t *testing.T) {
		p := startConnectProxy(t)
		conn, err := dialWithDSCP(context.Background(), target.Addr().String(), 46, "ua", mustProxyURL(t, p.addr))
		require.NoError(t, err)
		defer conn.Close()
		assert.Equal(t, p.addr, conn.RemoteAddr().String(), "connection must go to the proxy")
		assert.Equal(t, []string{target.Addr().String()}, p.targets())
		assert.Equal(t, 46<<2, tosOfConn(t, conn))
	})

	t.Run("no_proxy_dials_directly", func(t *testing.T) {
		p := startConnectProxy(t)
		conn, err := dialWithDSCP(context.Background(), target.Addr().String(), 46, "ua", nil)
		require.NoError(t, err)
		defer conn.Close()
		assert.Equal(t, target.Addr().String(), conn.RemoteAddr().String())
		assert.Empty(t, p.targets())
		assert.Equal(t, 46<<2, tosOfConn(t, conn))
	})

	t.Run("data_after_connect_response_kept", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		defer l.Close()
		go func() {
			c, aerr := l.Accept()
			if aerr != nil {
				return
			}
			defer c.Close()
			if _, rerr := http.ReadRequest(bufio.NewReader(c)); rerr != nil {
				return
			}
			// Response and the first upstream bytes in a single write.
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\nserver-preface")
			_, _ = io.Copy(io.Discard, c) // returns once the client closes
		}()
		conn, err := dialWithDSCP(context.Background(), "upstream.example:4317", 46, "ua", mustProxyURL(t, l.Addr().String()))
		require.NoError(t, err)
		defer conn.Close()
		buf := make([]byte, len("server-preface"))
		_, err = io.ReadFull(conn, buf)
		require.NoError(t, err)
		assert.Equal(t, "server-preface", string(buf))
		require.NoError(t, confignet.ApplyDSCP(conn, 46), "socket must stay reachable through the wrapper")
	})

	t.Run("proxy_address_defaults_to_443_like_grpc", func(t *testing.T) {
		assert.Equal(t, "proxy.example:443", proxyAddress(mustProxyURL(t, "proxy.example")))
		assert.Equal(t, "proxy.example:3128", proxyAddress(mustProxyURL(t, "proxy.example:3128")))
		assert.Equal(t, "[2001:db8::1]:443", proxyAddress(mustProxyURL(t, "[2001:db8::1]")))
	})

	t.Run("proxy_refuses_connect", func(t *testing.T) {
		p := startConnectProxy(t)
		_, err := dialWithDSCP(context.Background(), "127.0.0.1:1", 46, "ua", mustProxyURL(t, p.addr))
		require.ErrorContains(t, err, "refused CONNECT")
	})

	t.Run("proxy_unreachable", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		addr := l.Addr().String()
		require.NoError(t, l.Close())
		_, err = dialWithDSCP(context.Background(), target.Addr().String(), 46, "ua", mustProxyURL(t, addr))
		require.ErrorContains(t, err, "failed to dial proxy")
	})

	t.Run("proxy_credentials_and_user_agent_sent", func(t *testing.T) {
		reqs := make(chan *http.Request, 1)
		addr := startFakeProxy(t, func(c net.Conn, req *http.Request) {
			reqs <- req
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
		})
		proxyURL, err := url.Parse("http://user:secret@" + addr)
		require.NoError(t, err)
		conn, err := dialWithDSCP(context.Background(), "upstream.example:4317", 46, "test-agent", proxyURL)
		require.NoError(t, err)
		defer conn.Close()
		req := <-reqs
		assert.Equal(t, "upstream.example:4317", req.Host)
		assert.Equal(t, "test-agent", req.Header.Get("User-Agent"))
		assert.Equal(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("user:secret")), req.Header.Get("Proxy-Authorization"))
	})

	t.Run("proxy_closes_without_response", func(t *testing.T) {
		addr := startFakeProxy(t, func(net.Conn, *http.Request) {})
		_, err := dialWithDSCP(context.Background(), "upstream.example:4317", 46, "ua", mustProxyURL(t, addr))
		require.ErrorContains(t, err, "failed to read CONNECT response")
	})

	t.Run("context_canceled_during_handshake", func(t *testing.T) {
		// The proxy never answers, so only the context can end the handshake.
		addr := startFakeProxy(t, func(c net.Conn, _ *http.Request) { _, _ = io.Copy(io.Discard, c) })
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_, err := dialWithDSCP(ctx, "upstream.example:4317", 46, "ua", mustProxyURL(t, addr))
		require.ErrorContains(t, err, "failed to read CONNECT response")
	})
}

// startFakeProxy accepts one connection, reads its request and passes both to
// handle. The connection is closed when handle returns.
func startFakeProxy(t *testing.T, handle func(net.Conn, *http.Request)) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	done := make(chan struct{})
	t.Cleanup(func() {
		_ = l.Close()
		<-done
	})
	go func() {
		defer close(done)
		c, aerr := l.Accept()
		if aerr != nil {
			return
		}
		defer c.Close()
		req, rerr := http.ReadRequest(bufio.NewReader(c))
		if rerr != nil {
			return
		}
		handle(c, req)
	}()
	return l.Addr().String()
}

func TestConnectThroughProxy_Errors(t *testing.T) {
	proxyURL := mustProxyURL(t, "proxy.example:3128")

	t.Run("write_fails", func(t *testing.T) {
		client, server := net.Pipe()
		require.NoError(t, server.Close())
		defer client.Close()
		_, err := connectThroughProxy(context.Background(), client, "upstream.example:4317", proxyURL, "")
		require.ErrorContains(t, err, "failed to send CONNECT")
	})

	t.Run("context_canceled_after_response", func(t *testing.T) {
		client, server := net.Pipe()
		defer client.Close()
		defer server.Close()
		go func() {
			if _, err := http.ReadRequest(bufio.NewReader(server)); err == nil {
				_, _ = io.WriteString(server, "HTTP/1.1 200 OK\r\n\r\n")
			}
		}()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		// The context ends right after the proxy response arrives.
		conn := &cancelOnReadConn{Conn: client, cancel: cancel}
		_, err := connectThroughProxy(ctx, conn, "upstream.example:4317", proxyURL, "")
		require.ErrorIs(t, err, context.Canceled)
	})
}

// cancelOnReadConn cancels a context after each successful read.
type cancelOnReadConn struct {
	net.Conn
	cancel context.CancelFunc
}

func (c *cancelOnReadConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.cancel()
	return n, err
}

func TestClientConfig_DSCP_ProxyLookupError(t *testing.T) {
	useProxyFunc(t, func(*http.Request) (*url.URL, error) { return nil, errors.New("bad proxy config") })
	cc := ClientConfig{Endpoint: "collector.example:4317", TLS: configtls.ClientConfig{Insecure: true}, DSCP: 46}

	_, _, err := cc.dscpDialer()
	require.ErrorContains(t, err, "failed to determine proxy")
	_, err = cc.ToClientConn(context.Background(), nil, componenttest.NewNopTelemetrySettings())
	require.ErrorContains(t, err, "bad proxy config")
}

func TestClientConfig_DSCP_ThroughProxy(t *testing.T) {
	// The endpoint host does not resolve, so the export only succeeds if it is
	// tunneled through the proxy, as gRPC's built-in proxy support does when no
	// custom dialer is set.
	const host = "collector.dscp-proxy-test.invalid:4317"
	for _, tt := range []struct {
		name     string
		endpoint string
		dscp     int
	}{
		{name: "dscp_host_port", endpoint: host, dscp: 46},
		{name: "dscp_dns_scheme", endpoint: "dns:///" + host, dscp: 46},
		{name: "dscp_http_scheme", endpoint: "http://" + host, dscp: 46},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ts := &grpcTraceServer{}
			server, addr := ts.startTestServer(t, configoptional.Some(ServerConfig{
				NetAddr: confignet.AddrConfig{Endpoint: "localhost:0", Transport: confignet.TransportTypeTCP},
			}))
			// Cleanups run in reverse order: the proxy tunnels close before the server stops.
			t.Cleanup(server.Stop)

			p := startConnectProxy(t)
			p.upstream = addr
			useProxy(t, "http://"+p.addr)

			cc := ClientConfig{
				Endpoint: tt.endpoint,
				TLS:      configtls.ClientConfig{Insecure: true},
				DSCP:     tt.dscp,
			}
			require.NoError(t, cc.Validate())
			conn, err := cc.ToClientConn(context.Background(), nil, componenttest.NewNopTelemetrySettings())
			require.NoError(t, err)
			defer conn.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err = ptraceotlp.NewGRPCClient(conn).Export(ctx, ptraceotlp.NewExportRequest(), grpc.WaitForReady(true))
			require.NoError(t, err)
			// gRPC may reconnect, so every CONNECT is checked rather than their number.
			targets := p.targets()
			require.NotEmpty(t, targets, "export must be tunneled through the proxy")
			for _, got := range targets {
				assert.Equal(t, host, got)
			}
		})
	}
}

func TestClientConfig_DSCPDialer(t *testing.T) {
	useProxy(t, "http://proxy.example:3128", "direct.example:4317")
	for _, tt := range []struct{ endpoint, want string }{
		{"collector.example:4317", "passthrough:///collector.example:4317"},
		{"dns:///collector.example:4317", "passthrough:///collector.example:4317"},
		{"https://collector.example:4317", "passthrough:///collector.example:4317"},
		{"direct.example:4317", "direct.example:4317"},
		{"dns:///direct.example:4317", "dns:///direct.example:4317"},
		{"passthrough:///collector.example:4317", "passthrough:///collector.example:4317"},
		{"passthrough:///direct.example:4317", "passthrough:///direct.example:4317"},
		{"xds:///collector.example", "xds:///collector.example"},
		// Not a valid URL: left to gRPC, which reports the error.
		{"dns:///%zz:4317", "dns:///%zz:4317"},
	} {
		t.Run(tt.endpoint, func(t *testing.T) {
			cc := ClientConfig{Endpoint: tt.endpoint, DSCP: 46}
			got, dialOpt, err := cc.dscpDialer()
			require.NoError(t, err)
			assert.NotNil(t, dialOpt)
			assert.Equal(t, tt.want, got)
		})
	}
}

// A NO_PROXY entry that matches the endpoint host name must keep the connection
// direct, even though gRPC resolves the name and hands the dialer an IP address.
func TestClientConfig_DSCP_NoProxyMatchesHostname(t *testing.T) {
	ts := &grpcTraceServer{}
	server, addr := ts.startTestServer(t, configoptional.Some(ServerConfig{
		NetAddr: confignet.AddrConfig{Endpoint: "localhost:0", Transport: confignet.TransportTypeTCP},
	}))
	t.Cleanup(server.Stop)
	_, port, err := net.SplitHostPort(addr)
	require.NoError(t, err)

	p := startConnectProxy(t)
	proxyURL, err := url.Parse("http://" + p.addr)
	require.NoError(t, err)
	// Behaves like NO_PROXY=localhost: matches the host name only, not its IP.
	useProxyFunc(t, func(r *http.Request) (*url.URL, error) {
		if r.URL.Hostname() == "localhost" {
			return nil, nil
		}
		return proxyURL, nil
	})

	cc := ClientConfig{
		Endpoint: "localhost:" + port,
		TLS:      configtls.ClientConfig{Insecure: true},
		DSCP:     46,
	}
	require.NoError(t, cc.Validate())
	conn, err := cc.ToClientConn(context.Background(), nil, componenttest.NewNopTelemetrySettings())
	require.NoError(t, err)
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = ptraceotlp.NewGRPCClient(conn).Export(ctx, ptraceotlp.NewExportRequest(), grpc.WaitForReady(true))
	require.NoError(t, err)
	assert.Empty(t, p.targets(), "a NO_PROXY match on the host name must not use the proxy")
}
