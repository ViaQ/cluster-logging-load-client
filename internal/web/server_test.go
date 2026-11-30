package web

import (
	"context"
	"net"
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
})
