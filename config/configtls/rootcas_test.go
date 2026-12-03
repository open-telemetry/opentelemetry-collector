// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package configtls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/config/configopaque"
	"go.opentelemetry.io/collector/config/configtls/internal/metadata"
	"go.opentelemetry.io/collector/internal/testutil"
)

// newCAPEM returns a PEM encoded self-signed CA certificate.
func newCAPEM(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func poolFromPEM(t *testing.T, caPEM string) *x509.CertPool {
	t.Helper()
	pool, err := Config{}.loadCertPem([]byte(caPEM))
	require.NoError(t, err)
	return pool
}

func readTestdata(t *testing.T, name string) configopaque.String {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return configopaque.String(b)
}

func TestLoadTLSConfigRejectsCAFileReload(t *testing.T) {
	cfg := ClientConfig{ReloadCAFile: true, Config: Config{CAFile: filepath.Join("testdata", "ca-1.crt")}}
	_, err := cfg.LoadTLSConfig(t.Context())
	require.ErrorContains(t, err, "does not support reloading the CA file")
}

func TestLoadReloadableTLSConfigDisabled(t *testing.T) {
	tests := []struct {
		name string
		cfg  ClientConfig
	}{
		{
			name: "ca_file_reload not set",
			cfg:  ClientConfig{Config: Config{CAFile: filepath.Join("testdata", "ca-1.crt")}},
		},
		{
			name: "no ca_file",
			cfg:  ClientConfig{ReloadCAFile: true, Config: Config{CAPem: readTestdata(t, "ca-1.crt")}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, rootCAsFunc, err := tt.cfg.LoadReloadableTLSConfig(t.Context())
			require.NoError(t, err)
			assert.Nil(t, rootCAsFunc)
		})
	}
}

func TestLoadReloadableTLSConfigFeatureGateDisabled(t *testing.T) {
	testutil.SetFeatureGate(t, metadata.PkgConfigtlsReloadCAFileFeatureGate.ID(), false)
	cfg := ClientConfig{ReloadCAFile: true, Config: Config{CAFile: filepath.Join("testdata", "ca-1.crt")}}
	_, rootCAsFunc, err := cfg.LoadReloadableTLSConfig(t.Context())
	require.NoError(t, err)
	assert.Nil(t, rootCAsFunc)
}

func TestClientConfigValidateCAFileReload(t *testing.T) {
	tests := []struct {
		name    string
		cfg     ClientConfig
		wantErr string
	}{
		{
			name: "with ca_file",
			cfg:  ClientConfig{ReloadCAFile: true, Config: Config{CAFile: filepath.Join("testdata", "ca-1.crt")}},
		},
		{
			name:    "without ca_file",
			cfg:     ClientConfig{ReloadCAFile: true},
			wantErr: "ca_file_reload requires ca_file to be set",
		},
		{
			name:    "with ca_pem",
			cfg:     ClientConfig{ReloadCAFile: true, Config: Config{CAPem: "unused"}},
			wantErr: "ca_file_reload requires ca_file to be set",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tt.wantErr)
		})
	}
}

func TestLoadReloadableTLSConfigInvalidFile(t *testing.T) {
	cfg := ClientConfig{ReloadCAFile: true, Config: Config{CAFile: filepath.Join("testdata", "testCA-bad.txt")}}
	_, _, err := cfg.LoadReloadableTLSConfig(t.Context())
	assert.ErrorContains(t, err, "failed to load CA file")
}

func TestLoadReloadableTLSConfigReloadsModifiedFile(t *testing.T) {
	oldCA, newCA := newCAPEM(t), newCAPEM(t)
	caFile := filepath.Join(t.TempDir(), "ca.crt")
	writeFile(t, caFile, oldCA)

	cfg := ClientConfig{ReloadCAFile: true, Config: Config{CAFile: caFile}}
	_, rootCAsFunc, err := cfg.LoadReloadableTLSConfig(t.Context())
	require.NoError(t, err)
	require.NotNil(t, rootCAsFunc)
	assert.True(t, rootCAsFunc().Equal(poolFromPEM(t, oldCA)))

	writeFile(t, caFile, newCA)
	assert.Eventually(t, func() bool {
		return rootCAsFunc().Equal(poolFromPEM(t, newCA))
	}, 5*defaultClientCAsReloadInterval, 50*time.Millisecond)
}

func TestCAFileReloaderKeepsPoolOnInvalidFile(t *testing.T) {
	caPEM := newCAPEM(t)
	caFile := filepath.Join(t.TempDir(), "ca.crt")
	writeFile(t, caFile, caPEM)

	reloader, err := newClientCAsReloader(caFile, caFileLoader{Config{CAFile: caFile}})
	require.NoError(t, err)

	// A file that can no longer be loaded keeps the last good pool. Drive the
	// check with an explicit time instead of waiting for reloadInterval.
	writeFile(t, caFile, "not a certificate")
	reloader.lock.Lock()
	reloader.reloadIfModified(reloader.lastCheck.Add(reloader.reloadInterval))
	reloader.lock.Unlock()

	require.Error(t, reloader.getLastError())
	assert.True(t, reloader.getCertPool().Equal(poolFromPEM(t, caPEM)))
}
