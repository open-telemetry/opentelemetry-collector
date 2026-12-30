// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package configgrpc // import "go.opentelemetry.io/collector/config/configgrpc"

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"google.golang.org/grpc"

	"go.opentelemetry.io/collector/config/confignet"
)

// proxyFromEnvironment is overridden in tests, because http.ProxyFromEnvironment
// reads the environment only once per process.
var proxyFromEnvironment = http.ProxyFromEnvironment

// proxyForAddr returns the proxy configured in the environment (HTTPS_PROXY,
// NO_PROXY) for addr, or nil if no proxy applies. It uses the same lookup as
// gRPC's built-in proxy support.
func proxyForAddr(addr string) (*url.URL, error) {
	return proxyFromEnvironment(&http.Request{URL: &url.URL{Scheme: "https", Host: addr}})
}

// dscpProxy decides, once and from the unresolved endpoint, whether the DSCP
// dialer must go through the proxy configured in the environment. gRPC takes
// the same decision from the target host name, before it resolves it, so a
// NO_PROXY entry that matches the host name is honored even though the dialer
// later receives a resolved IP address. It returns the proxy (nil if none
// applies) and the unresolved host:port. Only plain host:port, http(s):// and
// dns:/// or passthrough:/// endpoints are looked up; any other resolver scheme
// is dialed directly.
func (cc *ClientConfig) dscpProxy() (proxyURL *url.URL, hostPort string, err error) {
	target := cc.grpcDialTarget()
	switch {
	case !strings.Contains(target, "://"):
		hostPort = target
	case strings.HasPrefix(target, "dns:") || strings.HasPrefix(target, "passthrough:"):
		u, perr := url.Parse(target)
		if perr != nil {
			return nil, "", nil
		}
		hostPort = strings.TrimPrefix(u.Path, "/")
	default:
		return nil, "", nil
	}
	proxyURL, err = proxyForAddr(hostPort)
	if err != nil {
		return nil, "", fmt.Errorf("failed to determine proxy for %q: %w", hostPort, err)
	}
	return proxyURL, hostPort, nil
}

// dscpDialer returns the target to pass to grpc.NewClient and the dialer that
// marks outgoing sockets with the DSCP value. The proxy is looked up once and
// used for both. A custom dialer disables gRPC's built-in proxy support,
// including its rule that a "dns" target is not resolved locally when a proxy
// applies (the proxy resolves it). To keep that behavior, when a proxy applies
// the target is rewritten to "passthrough" so the dialer receives the
// unresolved host:port. Otherwise the target is returned unchanged.
func (cc *ClientConfig) dscpDialer() (string, grpc.DialOption, error) {
	proxyURL, hostPort, err := cc.dscpProxy()
	if err != nil {
		return "", nil, err
	}
	target := cc.grpcDialTarget()
	if proxyURL != nil {
		target = "passthrough:///" + hostPort
	}
	dscp, userAgent := cc.DSCP, cc.UserAgent
	return target, grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) {
		return dialWithDSCP(ctx, addr, dscp, userAgent, proxyURL)
	}), nil
}

// dialWithDSCP dials addr with the DSCP value set on the socket. If proxyURL is
// not nil, the socket to the proxy is marked and an HTTP CONNECT tunnel to addr
// is opened through it, as gRPC does without a custom dialer. The proxy
// decision is made by the caller, see dscpDialer, because addr may already be a
// resolved IP address here.
func dialWithDSCP(ctx context.Context, addr string, dscp int, userAgent string, proxyURL *url.URL) (net.Conn, error) {
	d := &net.Dialer{Control: confignet.DSCPDialControl(dscp)}

	if proxyURL == nil {
		return d.DialContext(ctx, "tcp", addr)
	}

	proxyAddr := proxyAddress(proxyURL)
	conn, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("failed to dial proxy %q: %w", proxyAddr, err)
	}
	tunnel, err := connectThroughProxy(ctx, conn, addr, proxyURL, userAgent)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return tunnel, nil
}

// proxyAddress returns the host:port to dial for proxyURL. As in gRPC, a proxy
// URL without a port gets port 443 and the proxy URL scheme is not looked at.
func proxyAddress(proxyURL *url.URL) string {
	if proxyURL.Port() == "" {
		return net.JoinHostPort(proxyURL.Hostname(), "443")
	}
	return proxyURL.Host
}

// connectThroughProxy performs the HTTP CONNECT handshake for addr on conn and
// returns the tunneled connection.
func connectThroughProxy(ctx context.Context, conn net.Conn, addr string, proxyURL *url.URL, userAgent string) (net.Conn, error) {
	// Unblock the handshake if the context ends while it is in progress.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	req := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Host: addr},
		Host:   addr,
		Header: http.Header{},
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	if u := proxyURL.User; u != nil {
		pw, _ := u.Password()
		req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(u.Username()+":"+pw)))
	}
	if err := req.Write(conn); err != nil {
		return nil, fmt.Errorf("failed to send CONNECT to proxy %q: %w", proxyURL.Host, err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return nil, fmt.Errorf("failed to read CONNECT response from proxy %q: %w", proxyURL.Host, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("proxy %q refused CONNECT to %q: %s", proxyURL.Host, addr, resp.Status)
	}
	if cerr := ctx.Err(); cerr != nil {
		return nil, cerr
	}
	// The server may already have sent data (e.g. its HTTP/2 settings) that
	// was read together with the proxy response; keep it for the caller.
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

// bufferedConn is a net.Conn whose reads are served from r first.
type bufferedConn struct {
	net.Conn
	r io.Reader
}

func (c *bufferedConn) Read(b []byte) (int, error) {
	return c.r.Read(b)
}

// NetConn returns the underlying connection.
func (c *bufferedConn) NetConn() net.Conn {
	return c.Conn
}
