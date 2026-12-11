// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package testutil // import "go.opentelemetry.io/collector/internal/testutil"

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestPKI is a root CA, an intermediate CA and a server certificate signed by
// the intermediate, generated at test time.
type TestPKI struct {
	// RootPEM is the PEM encoded root CA certificate.
	RootPEM []byte
	// RootPool is a CertPool containing only the root CA certificate.
	RootPool *x509.CertPool
	// ServerCert is the server certificate, followed by the intermediate CA.
	ServerCert tls.Certificate
}

// NewTestPKI generates a TestPKI whose server certificate is valid for host,
// which is an IP address or a DNS name.
// Keys use P-256, which keeps handshakes valid under GODEBUG=fips140=only.
func NewTestPKI(tb testing.TB, name, host string) TestPKI {
	tb.Helper()
	now := time.Now()
	newKey := func() *ecdsa.PrivateKey {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(tb, err)
		return key
	}
	sign := func(tmpl, parent *x509.Certificate, pub *ecdsa.PublicKey, signer *ecdsa.PrivateKey) *x509.Certificate {
		der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
		require.NoError(tb, err)
		cert, err := x509.ParseCertificate(der)
		require.NoError(tb, err)
		return cert
	}
	caTemplate := func(serial int64, cn string) *x509.Certificate {
		return &x509.Certificate{
			SerialNumber:          big.NewInt(serial),
			Subject:               pkix.Name{CommonName: cn},
			NotBefore:             now.Add(-time.Hour),
			NotAfter:              now.Add(time.Hour),
			KeyUsage:              x509.KeyUsageCertSign,
			BasicConstraintsValid: true,
			IsCA:                  true,
		}
	}

	rootKey := newKey()
	rootTmpl := caTemplate(1, name+" root")
	root := sign(rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)

	intKey := newKey()
	intermediate := sign(caTemplate(2, name+" intermediate"), root, &intKey.PublicKey, rootKey)

	leafKey := newKey()
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(3),
		Subject:      pkix.Name{CommonName: name + " server"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(host); ip != nil {
		leafTmpl.IPAddresses = []net.IP{ip}
	} else {
		leafTmpl.DNSNames = []string{host}
	}
	leaf := sign(leafTmpl, intermediate, &leafKey.PublicKey, intKey)

	pool := x509.NewCertPool()
	pool.AddCert(root)
	return TestPKI{
		RootPEM:  pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: root.Raw}),
		RootPool: pool,
		ServerCert: tls.Certificate{
			Certificate: [][]byte{leaf.Raw, intermediate.Raw},
			PrivateKey:  leafKey,
			Leaf:        leaf,
		},
	}
}
