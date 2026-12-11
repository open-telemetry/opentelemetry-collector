// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package confighttp // import "go.opentelemetry.io/collector/config/confighttp"

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"sync"

	"go.uber.org/zap"

	"go.opentelemetry.io/collector/config/configtls"
)

// dialTLSWithReloadedRootCAs returns a DialTLSContext function for transport
// that establishes each new TLS connection with a clone of the transport's
// TLSClientConfig whose RootCAs are set to the current pool returned by
// rootCAs. Server certificate verification is left to crypto/tls.
//
// It mirrors how net/http itself layers TLS over a plain connection, see
// persistConn.addTLS in
// https://github.com/golang/go/blob/go1.26.0/src/net/http/transport.go.
//
// net/http does not use DialTLSContext for the TLS session to the target
// through an HTTP proxy, so in that case the RootCAs of TLSClientConfig apply.
func dialTLSWithReloadedRootCAs(transport *http.Transport, rootCAs configtls.RootCAsFunc) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		// Like net/http, use the server name from the config if set, and the
		// host being dialed otherwise.
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}

		// Clone at dial time rather than once up front: net/http adds the
		// HTTP/2 ALPN protocol to TLSClientConfig when configuring HTTP/2.
		// TLSClientConfig is always set when this dialer is installed.
		cfg := transport.TLSClientConfig.Clone()
		cfg.RootCAs = rootCAs()
		if cfg.ServerName == "" {
			cfg.ServerName = host
		}

		rawConn, err := transport.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}

		if transport.TLSHandshakeTimeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, transport.TLSHandshakeTimeout)
			defer cancel()
		}
		tlsConn := tls.Client(rawConn, cfg)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = rawConn.Close()
			return nil, err
		}
		return tlsConn, nil
	}
}

// warnOnFirstProxy wraps proxy to log a warning the first time a request is
// sent through a proxy. The TLS session to the target through a proxy does not
// use DialTLSContext, so tls::ca_file_reload has no effect on it.
func warnOnFirstProxy(proxy func(*http.Request) (*url.URL, error), logger *zap.Logger) func(*http.Request) (*url.URL, error) {
	var once sync.Once
	return func(req *http.Request) (*url.URL, error) {
		proxyURL, err := proxy(req)
		if err == nil && proxyURL != nil {
			once.Do(func() {
				logger.Warn("tls::ca_file_reload has no effect on connections through a proxy set in the environment (HTTPS_PROXY); the CA file is loaded only at startup")
			})
		}
		return proxyURL, err
	}
}
