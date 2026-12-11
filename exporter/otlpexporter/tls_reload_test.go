// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otlpexporter

import (
	"context"
	"crypto/tls"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configgrpc"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configtls"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.opentelemetry.io/collector/internal/testutil"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
)

type nopLogsServer struct {
	plogotlp.UnimplementedGRPCServer
}

func (*nopLogsServer) Export(context.Context, plogotlp.ExportRequest) (plogotlp.ExportResponse, error) {
	return plogotlp.NewExportResponse(), nil
}

// startTLSLogsServer starts an OTLP logs gRPC server on addr presenting cert.
func startTLSLogsServer(t *testing.T, addr string, cert tls.Certificate) *grpc.Server {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	require.NoError(t, err)
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS12,
		// P-256 keeps the handshake valid under GODEBUG=fips140=only.
		CurvePreferences: []tls.CurveID{tls.CurveP256},
		Certificates:     []tls.Certificate{cert},
	})))
	plogotlp.RegisterGRPCServer(srv, &nopLogsServer{})
	go func() { _ = srv.Serve(ln) }()
	return srv
}

// TestExportAfterCARotation reproduces
// https://github.com/open-telemetry/opentelemetry-collector/issues/11265 for
// the gRPC exporter: the server rotates to a certificate issued by a new CA and
// the CA file referenced by tls::ca_file is updated on disk. With
// tls::ca_file_reload set, the exporter must pick up the new CA without being
// restarted.
func TestExportAfterCARotation(t *testing.T) {
	oldPKI, newPKI := testutil.NewTestPKI(t, "old", "127.0.0.1"), testutil.NewTestPKI(t, "new", "127.0.0.1")

	// Reserve a port so the server can be restarted on the same address.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())

	srv := startTLSLogsServer(t, addr, oldPKI.ServerCert)
	t.Cleanup(func() { srv.Stop() })

	caFile := filepath.Join(t.TempDir(), "ca.crt")
	require.NoError(t, os.WriteFile(caFile, oldPKI.RootPEM, 0o600))

	factory := NewFactory()
	cfg := factory.CreateDefaultConfig().(*Config)
	// Disable queuing and retries so that ConsumeLogs reports the export result.
	cfg.QueueConfig = configoptional.None[exporterhelper.QueueBatchConfig]()
	cfg.RetryConfig.Enabled = false
	cfg.ClientConfig = configgrpc.ClientConfig{
		Endpoint: addr,
		TLS: configtls.ClientConfig{
			ReloadCAFile: true,
			Config: configtls.Config{
				CAFile:           caFile,
				CurvePreferences: []string{"P256"},
			},
		},
	}
	exp, err := factory.CreateLogs(context.Background(), exportertest.NewNopSettings(factory.Type()), cfg)
	require.NoError(t, err)
	require.NoError(t, exp.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, exp.Shutdown(context.Background())) })

	export := func() error {
		return exp.ConsumeLogs(context.Background(), plog.NewLogs())
	}

	require.NoError(t, export(), "export must succeed against the initial CA")

	// Server rotates to the new CA. Restarting it drops the existing connection
	// so the exporter has to perform a fresh handshake.
	srv.Stop()
	srv = startTLSLogsServer(t, addr, newPKI.ServerCert)
	require.Eventually(t, func() bool {
		err := export()
		return err != nil && strings.Contains(err.Error(), "certificate signed by unknown authority")
	}, 10*time.Second, 50*time.Millisecond,
		"export must fail while the client still trusts only the old CA")

	// The CA file is rotated on disk; the exporter must pick it up for new
	// connections.
	require.NoError(t, os.WriteFile(caFile, newPKI.RootPEM, 0o600))
	require.Eventually(t, func() bool {
		return export() == nil
	}, 10*time.Second, 50*time.Millisecond,
		"export must succeed after the CA file was reloaded")
}
