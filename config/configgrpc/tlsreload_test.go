// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package configgrpc

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configtls"
	"go.opentelemetry.io/collector/internal/testutil"
)

// handshake performs a client handshake with creds against a TLS server on
// 127.0.0.1 presenting cert.
func handshake(t *testing.T, creds credentials.TransportCredentials, cert tls.Certificate) error {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		defer conn.Close()
		_ = tls.Server(conn, &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
			// P-256 keeps the handshake valid under GODEBUG=fips140=only.
			CurvePreferences: []tls.CurveID{tls.CurveP256},
			NextProtos:       []string{"h2"},
		}).Handshake()
	}()

	rawConn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer rawConn.Close()
	conn, _, err := creds.ClientHandshake(t.Context(), ln.Addr().String(), rawConn)
	if err == nil {
		_ = conn.Close()
	}
	return err
}

func TestReloadingRootCAsCredentials(t *testing.T) {
	oldPKI := testutil.NewTestPKI(t, "old", "127.0.0.1")
	newPKI := testutil.NewTestPKI(t, "new", "127.0.0.1")
	oldCert, newCert := oldPKI.ServerCert, newPKI.ServerCert

	var pool atomic.Pointer[x509.CertPool]
	pool.Store(oldPKI.RootPool)
	base := &tls.Config{MinVersion: tls.VersionTLS12, CurvePreferences: []tls.CurveID{tls.CurveP256}}
	creds := newReloadingRootCAsCredentials(base, pool.Load)

	require.NoError(t, handshake(t, creds, oldCert))
	require.ErrorContains(t, handshake(t, creds, newCert), "certificate signed by unknown authority")

	pool.Store(newPKI.RootPool)
	require.NoError(t, handshake(t, creds, newCert))
	require.NoError(t, handshake(t, creds.Clone(), newCert), "a clone must keep reloading")
	assert.Equal(t, "tls", creds.Info().SecurityProtocol)
}

func TestReloadingRootCAsCredentialsVerifiesIPAddress(t *testing.T) {
	// The certificate is issued by the trusted CA, but for a different IP
	// address than the one being dialed.
	pki := testutil.NewTestPKI(t, "test", "127.0.0.2")
	cert, pool := pki.ServerCert, pki.RootPool
	base := &tls.Config{MinVersion: tls.VersionTLS12, CurvePreferences: []tls.CurveID{tls.CurveP256}}
	creds := newReloadingRootCAsCredentials(base, func() *x509.CertPool { return pool })

	require.ErrorContains(t, handshake(t, creds, cert), "certificate is valid for 127.0.0.2, not 127.0.0.1")
}

func TestToClientConnReloadCAFile(t *testing.T) {
	pki := testutil.NewTestPKI(t, "test", "127.0.0.1")
	caFile := filepath.Join(t.TempDir(), "ca.crt")
	require.NoError(t, os.WriteFile(caFile, pki.RootPEM, 0o600))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		MinVersion:       tls.VersionTLS12,
		CurvePreferences: []tls.CurveID{tls.CurveP256},
		Certificates:     []tls.Certificate{pki.ServerCert},
	})))
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(srv.Stop)

	cfg := NewDefaultClientConfig()
	cfg.Endpoint = ln.Addr().String()
	cfg.TLS = configtls.ClientConfig{ReloadCAFile: true, Config: configtls.Config{CAFile: caFile, CurvePreferences: []string{"P256"}}}
	conn, err := cfg.ToClientConn(t.Context(), nil, componenttest.NewNopTelemetrySettings())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })

	// The server registers no services, so a call that gets through the TLS
	// handshake fails with Unimplemented rather than Unavailable.
	err = conn.Invoke(t.Context(), "/test.Service/Method", &emptypb.Empty{}, &emptypb.Empty{})
	assert.Equal(t, codes.Unimplemented, status.Code(err), "unexpected error: %v", err)
}

func TestToClientConnReloadCAFileInvalidFile(t *testing.T) {
	caFile := filepath.Join(t.TempDir(), "ca.crt")
	require.NoError(t, os.WriteFile(caFile, []byte("not a certificate"), 0o600))

	cfg := NewDefaultClientConfig()
	cfg.Endpoint = "localhost:1234"
	cfg.TLS = configtls.ClientConfig{ReloadCAFile: true, Config: configtls.Config{CAFile: caFile}}
	_, err := cfg.ToClientConn(t.Context(), nil, componenttest.NewNopTelemetrySettings())
	require.ErrorContains(t, err, "failed to load CA file")
}
