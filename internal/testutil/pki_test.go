// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"crypto/x509"
	"encoding/pem"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewTestPKI(t *testing.T) {
	pki := NewTestPKI(t, "test", "127.0.0.1")

	block, _ := pem.Decode(pki.RootPEM)
	require.NotNil(t, block)
	root, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	assert.True(t, root.IsCA)
	assert.True(t, pki.RootPool.Equal(func() *x509.CertPool {
		p := x509.NewCertPool()
		p.AddCert(root)
		return p
	}()))

	require.Len(t, pki.ServerCert.Certificate, 2)
	intermediate, err := x509.ParseCertificate(pki.ServerCert.Certificate[1])
	require.NoError(t, err)
	intermediates := x509.NewCertPool()
	intermediates.AddCert(intermediate)

	leaf := pki.ServerCert.Leaf
	_, err = leaf.Verify(x509.VerifyOptions{
		DNSName:       "127.0.0.1",
		Roots:         pki.RootPool,
		Intermediates: intermediates,
	})
	require.NoError(t, err)

	_, err = leaf.Verify(x509.VerifyOptions{
		DNSName:       "127.0.0.2",
		Roots:         pki.RootPool,
		Intermediates: intermediates,
	})
	assert.Error(t, err)
}
