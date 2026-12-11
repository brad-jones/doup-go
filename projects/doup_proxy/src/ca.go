package src

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
	"golang.org/x/sync/singleflight"
)

// maxLeaves is the most leaf certificates a CertAuthority keeps, the least recently used are minted again if need be.
const maxLeaves = 1000

// CertAuthority is a throwaway certificate authority that lives only in the sidecar proxy, used (through goproxy) to
// mint a certificate for every host a plugin connects to. Only its certificate ever leaves the process.
type CertAuthority struct {
	cert    tls.Certificate
	certPEM string
	leaves  *leafStore
}

// NewCertAuthority creates a new ECDSA P-256 CA, valid for 2 years. goproxy's leaves are valid from 30 days ago for a
// year, so they always lie within it.
func NewCertAuthority() (*CertAuthority, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "doup proxy CA " + randomHex(4), Organization: []string{"doup"}},
		NotBefore:             now.Add(-31 * 24 * time.Hour),
		NotAfter:              now.Add(2 * 365 * 24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	cache, err := lru.New[string, *tls.Certificate](maxLeaves)
	if err != nil {
		return nil, err
	}
	return &CertAuthority{
		cert:    tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf},
		certPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		leaves:  &leafStore{cache: cache},
	}, nil
}

// CertPEM is the CA's certificate, which plugins must trust.
func (ca *CertAuthority) CertPEM() string {
	return ca.certPEM
}

// Certificate is the CA's certificate.
func (ca *CertAuthority) Certificate() *x509.Certificate {
	return ca.cert.Leaf
}

// leafStore keeps the leaves goproxy mints, one per host, implementing goproxy.CertStorage.
type leafStore struct {
	cache *lru.Cache[string, *tls.Certificate]
	group singleflight.Group
}

// Fetch returns the leaf for hostname, minting it with gen on first use. Connections to a host made at once wait for
// the one leaf.
func (s *leafStore) Fetch(hostname string, gen func() (*tls.Certificate, error)) (*tls.Certificate, error) {
	key := strings.ToLower(hostname)
	if cert, ok := s.cache.Get(key); ok {
		return cert, nil
	}
	cert, err, _ := s.group.Do(key, func() (any, error) {
		// A mint that finished between the lookup above & now has already added it.
		if cert, ok := s.cache.Get(key); ok {
			return cert, nil
		}
		cert, err := gen()
		if err != nil {
			return nil, err
		}
		s.cache.Add(key, cert)
		return cert, nil
	})
	if err != nil {
		return nil, err
	}
	return cert.(*tls.Certificate), nil
}
