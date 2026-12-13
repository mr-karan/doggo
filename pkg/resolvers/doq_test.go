package resolvers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/quic-go/quic-go"
)

// startSilentDOQServer reads one query, reports it on the returned channel and
// never answers.
func startSilentDOQServer(t *testing.T) (string, <-chan struct{}) {
	t.Helper()

	bootstrap := httptest.NewTLSServer(http.NotFoundHandler())
	tlsConfig := bootstrap.TLS.Clone()
	bootstrap.Close()
	tlsConfig.NextProtos = []string{"doq"}

	listener, err := quic.ListenAddr("127.0.0.1:0", tlsConfig, nil)
	if err != nil {
		t.Fatalf("ListenAddr: %v", err)
	}
	received := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		conn, err := listener.Accept(context.Background())
		if err != nil {
			return
		}
		stream, err := conn.AcceptStream(conn.Context())
		if err != nil {
			return
		}
		if _, err := io.ReadAll(stream); err != nil {
			return
		}
		close(received)
		<-conn.Context().Done()
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-stopped
	})
	return listener.Addr().String(), received
}

func TestDOQReadLimits(t *testing.T) {
	tests := []struct {
		name    string
		timeout time.Duration
		// cancel ends the caller's context once the server has the query.
		cancel bool
	}{
		{name: "timeout stops the read", timeout: 50 * time.Millisecond},
		{name: "context stops the read without a timeout", cancel: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, received := startSilentDOQServer(t)
			resolver, err := NewDOQResolver(server, Options{
				Logger:             discardLogger(),
				Timeout:            tt.timeout,
				InsecureSkipVerify: true,
			})
			if err != nil {
				t.Fatalf("NewDOQResolver: %v", err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancel {
				go func() {
					select {
					case <-received:
						cancel()
					case <-ctx.Done():
					}
				}()
			}

			question := dns.Question{Name: "example.test.", Qtype: dns.TypeA, Qclass: dns.ClassINET}
			_, err = resolver.Lookup(ctx, []dns.Question{question}, QueryFlags{RD: true})
			if err == nil || err.Error() != "timeout reading response" {
				t.Fatalf("Lookup error = %v, want timeout reading response", err)
			}
		})
	}
}
