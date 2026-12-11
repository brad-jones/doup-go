package src

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/elazarl/goproxy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheCAIsAThrowawayCA(t *testing.T) {
	ca, err := NewCertAuthority()
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(ca.CertPEM(), "-----BEGIN CERTIFICATE-----"))
	assert.True(t, ca.Certificate().IsCA)
	assert.Contains(t, ca.Certificate().Subject.CommonName, "doup proxy CA ")

	other, err := NewCertAuthority()
	require.NoError(t, err)
	assert.NotEqual(t, ca.CertPEM(), other.CertPEM())
}

func TestLeavesAreTrustedThroughTheCA(t *testing.T) {
	ca, err := NewCertAuthority()
	require.NoError(t, err)
	roots := x509.NewCertPool()
	roots.AddCert(ca.Certificate())
	mint := goproxy.TLSConfigFromCA(&ca.cert)

	for host, name := range map[string]string{"Example.com:443": "example.com", "[::1]:8443": "::1"} {
		config, err := mint(host, &goproxy.ProxyCtx{Proxy: goproxy.NewProxyHttpServer()})
		require.NoError(t, err, host)
		leaf, err := x509.ParseCertificate(config.Certificates[0].Certificate[0])
		require.NoError(t, err)
		_, err = leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: roots})
		assert.NoError(t, err, host)
		assert.True(t, leaf.NotAfter.Before(ca.Certificate().NotAfter), "a leaf must not outlive its CA")
		assert.True(t, leaf.NotBefore.After(ca.Certificate().NotBefore), "a leaf must not predate its CA")
	}
}

func TestLeavesAreMintedOncePerHost(t *testing.T) {
	ca, err := NewCertAuthority()
	require.NoError(t, err)
	var minted atomic.Int32
	gen := func() (*tls.Certificate, error) {
		minted.Add(1)
		return &tls.Certificate{}, nil
	}

	var wg sync.WaitGroup
	certs := make([]*tls.Certificate, 10)
	for i := range certs {
		wg.Go(func() {
			cert, err := ca.leaves.Fetch("Example.com", gen)
			assert.NoError(t, err)
			certs[i] = cert
		})
	}
	wg.Wait()
	cert, err := ca.leaves.Fetch("example.com", gen)
	require.NoError(t, err)
	for _, other := range certs {
		assert.Same(t, cert, other)
	}
	assert.Equal(t, int32(1), minted.Load())

	// Failures aren't kept.
	_, err = ca.leaves.Fetch("broken.com", func() (*tls.Certificate, error) { return nil, errors.New("nope") })
	assert.EqualError(t, err, "nope")
	_, err = ca.leaves.Fetch("broken.com", gen)
	assert.NoError(t, err)
}
