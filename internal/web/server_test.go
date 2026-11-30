package web

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"
)

var _ = Describe("Server", func() {
	newServer := func(addr string) *Server {
		return NewServer(ServerConfig{ListenAddress: addr}, logrus.New(), prometheus.NewRegistry())
	}

	start := func(s *Server) (ctx context.CancelFunc, wg *sync.WaitGroup, errCh chan error) {
		c, cancel := context.WithCancel(context.Background())
		wg = &sync.WaitGroup{}
		errCh = make(chan error, 1)
		s.Start(c, wg, errCh)
		return cancel, wg, errCh
	}

	AfterEach(func() {
		// drain any error channel created by a spec so goroutines exit
	})

	It("does not listen when the listen address is empty", func() {
		s := newServer("")
		cancel, wg, errCh := start(s)
		defer cancel()

		done := make(chan struct{})
		go func() {
			wg.Wait()
			close(done)
		}()

		// Disabled: the wait group must complete immediately and no error
		// may be reported (multiple loaders in one pod rely on this).
		Eventually(done, 50*time.Millisecond).Should(BeClosed())
		Consistently(errCh, 200*time.Millisecond).ShouldNot(Receive())
	})

	It("reports a listen error when the address is already in use", func() {
		// Occupy a port, then point the server at it: the bind failure must
		// surface on the error channel (this is how co-located loaders
		// used to die before the listen address became configurable).
		l, err := net.Listen("tcp", "127.0.0.1:0")
		Expect(err).ToNot(HaveOccurred())
		defer l.Close()

		s := newServer(l.Addr().String())
		cancel, _, errCh := start(s)
		defer cancel()

		Eventually(errCh, 5*time.Second).Should(Receive(MatchError(
			MatchRegexp("address already in use"),
		)))
	})

	It("stops after shutdown when TLS is configured", func() {
		// Regression: the TLS branch used to fall through to ListenAndServe,
		// so a TLS server that was shut down started a *second*, plain
		// HTTP listener and the component never stopped.
		certFile, keyFile := selfSignedCert()

		s := NewServer(ServerConfig{
			ListenAddress: "127.0.0.1:0",
			TLS:           &TLSConfig{CertificateFile: certFile, KeyFile: keyFile},
		}, logrus.New(), prometheus.NewRegistry())
		cancel, wg, _ := start(s)

		cancel() // shut the server down

		done := make(chan struct{})
		go func() {
			wg.Wait()
			close(done)
		}()
		Eventually(done, 5*time.Second).Should(BeClosed(),
			"TLS server component did not stop after shutdown")
	})
})

// selfSignedCert writes a throwaway self-signed certificate/key pair and
// returns their paths.
func selfSignedCert() (string, string) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	Expect(err).ToNot(HaveOccurred())

	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	Expect(err).ToNot(HaveOccurred())

	dir := GinkgoT().TempDir()
	certFile := filepath.Join(dir, "cert.pem")
	keyFile := filepath.Join(dir, "key.pem")

	certOut, err := os.Create(certFile)
	Expect(err).ToNot(HaveOccurred())
	defer certOut.Close()
	Expect(pem.Encode(certOut, &pem.Block{Type: "CERTIFICATE", Bytes: der})).To(Succeed())

	keyDER, err := x509.MarshalECPrivateKey(key)
	Expect(err).ToNot(HaveOccurred())
	keyOut, err := os.Create(keyFile)
	Expect(err).ToNot(HaveOccurred())
	defer keyOut.Close()
	Expect(pem.Encode(keyOut, &pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})).To(Succeed())

	return certFile, keyFile
}
