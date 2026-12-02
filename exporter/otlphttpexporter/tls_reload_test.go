// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otlphttpexporter

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/confighttp"
	"go.opentelemetry.io/collector/config/configtls"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.opentelemetry.io/collector/exporter/otlphttpexporter/internal/metadata"
	"go.opentelemetry.io/collector/internal/testutil"
	"go.opentelemetry.io/collector/pdata/plog"
)

// TestExportAfterCARotation reproduces
// https://github.com/open-telemetry/opentelemetry-collector/issues/11265:
// the server rotates to a certificate issued by a new CA and the CA file
// referenced by tls::ca_file is updated on disk. With tls::ca_file_reload set, the
// exporter must pick up the new CA without being restarted.
func TestExportAfterCARotation(t *testing.T) {
	oldPKI, newPKI := testutil.NewTestPKI(t, "old", "127.0.0.1"), testutil.NewTestPKI(t, "new", "127.0.0.1")

	var serverCert atomic.Pointer[tls.Certificate]
	serverCert.Store(&oldPKI.ServerCert)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	// Wrap the listener directly instead of using StartTLS: StartTLS installs a
	// default certificate that takes precedence over GetCertificate when the
	// client sends no SNI, which is the case when dialing an IP address.
	srv.Listener = tls.NewListener(srv.Listener, &tls.Config{
		MinVersion: tls.VersionTLS12,
		// P-256 keeps the handshake valid under GODEBUG=fips140=only.
		CurvePreferences: []tls.CurveID{tls.CurveP256},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return serverCert.Load(), nil
		},
	})
	srv.Start()
	defer srv.Close()
	endpoint := "https://" + srv.Listener.Addr().String() + "/v1/logs"

	caFile := filepath.Join(t.TempDir(), "ca.crt")
	require.NoError(t, os.WriteFile(caFile, oldPKI.RootPEM, 0o600))

	cfg := &Config{
		Encoding:     EncodingProto,
		LogsEndpoint: endpoint,
		ClientConfig: confighttp.ClientConfig{
			TLS: configtls.ClientConfig{
				ReloadCAFile: true,
				Config: configtls.Config{
					CAFile:           caFile,
					CurvePreferences: []string{"P256"},
				},
			},
		},
	}
	exp, err := createLogs(context.Background(), exportertest.NewNopSettings(metadata.Type), cfg)
	require.NoError(t, err)
	require.NoError(t, exp.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, exp.Shutdown(context.Background())) })

	export := func() error {
		return exp.ConsumeLogs(context.Background(), plog.NewLogs())
	}

	require.NoError(t, export(), "export must succeed against the initial CA")

	// Server rotates to the new CA. Drop pooled connections so the next export
	// performs a fresh handshake.
	serverCert.Store(&newPKI.ServerCert)
	srv.CloseClientConnections()
	require.ErrorContains(t, export(), "certificate signed by unknown authority",
		"export must fail while the client still trusts only the old CA")

	// The CA file is rotated on disk; the exporter must pick it up for new
	// connections.
	require.NoError(t, os.WriteFile(caFile, newPKI.RootPEM, 0o600))
	require.Eventually(t, func() bool {
		srv.CloseClientConnections()
		return export() == nil
	}, 10*time.Second, 50*time.Millisecond,
		"export must succeed after the CA file was reloaded")
}
