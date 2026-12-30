package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/mr-karan/doggo/internal/app"
	"github.com/mr-karan/doggo/pkg/resolvers"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

type webHTTP3Server struct {
	url         string
	protocol    atomic.Int32
	serverName  atomic.Value
	connections chan *quic.Conn
}

func startWebHTTP3Server(t *testing.T, responseStatus int) *webHTTP3Server {
	t.Helper()
	result := &webHTTP3Server{connections: make(chan *quic.Conn, 1)}
	result.serverName.Store("")

	bootstrap := httptest.NewTLSServer(http.NotFoundHandler())
	tlsConfig := bootstrap.TLS.Clone()
	bootstrap.Close()
	tlsConfig.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		result.serverName.Store(hello.ServerName)
		return nil, nil
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result.protocol.Store(int32(r.ProtoMajor))
		if responseStatus != http.StatusOK {
			http.Error(w, "resolver failure", responseStatus)
			return
		}
		wire, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		var request dns.Msg
		if err := request.Unpack(wire); err != nil {
			http.Error(w, "invalid DNS message", http.StatusBadRequest)
			return
		}
		response := new(dns.Msg)
		response.SetReply(&request)
		for _, question := range request.Question {
			if question.Qtype != dns.TypeA {
				continue
			}
			rr, err := dns.NewRR(fmt.Sprintf("%s 60 IN A 192.0.2.188", question.Name))
			if err == nil {
				response.Answer = append(response.Answer, rr)
			}
		}
		packed, err := response.Pack()
		if err != nil {
			http.Error(w, "failed to pack DNS response", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(packed)
	})

	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	server := &http3.Server{
		Handler:   handler,
		TLSConfig: tlsConfig,
		ConnContext: func(ctx context.Context, conn *quic.Conn) context.Context {
			select {
			case result.connections <- conn:
			default:
			}
			return ctx
		},
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(conn) }()
	t.Cleanup(func() {
		_ = server.Close()
		_ = conn.Close()
		select {
		case err := <-serveErr:
			if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
				t.Errorf("HTTP/3 server stopped with error: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("timed out waiting for HTTP/3 server shutdown")
		}
	})
	result.url = "https://" + conn.LocalAddr().String() + "/dns-query"
	return result
}

func TestHandleLookupUsesAndClosesHTTP3(t *testing.T) {
	tests := []struct {
		name           string
		resolverStatus int
		wantAPIStatus  int
	}{
		{name: "success", resolverStatus: http.StatusOK, wantAPIStatus: http.StatusOK},
		{name: "lookup error", resolverStatus: http.StatusServiceUnavailable, wantAPIStatus: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h3Server := startWebHTTP3Server(t, tt.resolverStatus)
			payload, err := json.Marshal(map[string]any{
				"query":                      []string{"example.test"},
				"type":                       []string{"A"},
				"nameservers":                []string{h3Server.url},
				"http3":                      true,
				"timeout":                    2,
				"skip_hostname_verification": true,
				"tls_hostname":               "resolver.test",
			})
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}

			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			testApp := app.New(logger, nil, "test")
			req := httptest.NewRequest(http.MethodPost, "/api/lookup/", bytes.NewReader(payload))
			recorder := httptest.NewRecorder()
			wrap(testApp, handleLookup).ServeHTTP(recorder, req)

			if recorder.Code != tt.wantAPIStatus {
				t.Fatalf("API status = %d, want %d; body: %s", recorder.Code, tt.wantAPIStatus, recorder.Body.String())
			}
			if tt.wantAPIStatus == http.StatusOK && !strings.Contains(recorder.Body.String(), "192.0.2.188") {
				t.Fatalf("API response missing HTTP/3 DNS answer: %s", recorder.Body.String())
			}
			if h3Server.protocol.Load() != 3 {
				t.Fatalf("resolver protocol = HTTP/%d, want HTTP/3", h3Server.protocol.Load())
			}
			if got := h3Server.serverName.Load().(string); got != "resolver.test" {
				t.Fatalf("TLS server name = %q, want resolver.test", got)
			}

			var connection *quic.Conn
			select {
			case connection = <-h3Server.connections:
			case <-time.After(2 * time.Second):
				t.Fatal("HTTP/3 server did not observe a QUIC connection")
			}
			select {
			case <-connection.Context().Done():
			case <-time.After(2 * time.Second):
				t.Fatal("web handler returned without closing its HTTP/3 transport")
			}
		})
	}
}

// startWebDOQServer answers every DNS over QUIC query with one A record.
func startWebDOQServer(t *testing.T) string {
	t.Helper()

	bootstrap := httptest.NewTLSServer(http.NotFoundHandler())
	tlsConfig := bootstrap.TLS.Clone()
	bootstrap.Close()
	tlsConfig.NextProtos = []string{"doq"}

	listener, err := quic.ListenAddr("127.0.0.1:0", tlsConfig, nil)
	if err != nil {
		t.Fatalf("ListenAddr: %v", err)
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			conn, err := listener.Accept(context.Background())
			if err != nil {
				return
			}
			// A failed exchange shows up in the API response.
			_ = answerDOQQuery(conn)
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-stopped
	})
	return "quic://" + listener.Addr().String()
}

func answerDOQQuery(conn *quic.Conn) error {
	stream, err := conn.AcceptStream(conn.Context())
	if err != nil {
		return err
	}
	// RFC 9250 prefixes each message with its length in two bytes.
	query, err := io.ReadAll(stream)
	if err != nil {
		return err
	}
	if len(query) < 2 {
		return io.ErrUnexpectedEOF
	}
	var request dns.Msg
	if err := request.Unpack(query[2:]); err != nil {
		return err
	}
	response := new(dns.Msg)
	response.SetReply(&request)
	rr, err := dns.NewRR("example.test. 60 IN A 192.0.2.53")
	if err != nil {
		return err
	}
	response.Answer = append(response.Answer, rr)
	packed, err := response.Pack()
	if err != nil {
		return err
	}
	if _, err := stream.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(packed))), packed...)); err != nil {
		return err
	}
	return stream.Close()
}

func TestHandleLookupDOQTimeout(t *testing.T) {
	nameserver := startWebDOQServer(t)

	tests := []struct {
		name    string
		timeout any
	}{
		// The web UI sends no timeout.
		{name: "omitted"},
		{name: "set", timeout: 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := map[string]any{
				"query":                      []string{"example.test."},
				"type":                       []string{"A"},
				"nameservers":                []string{nameserver},
				"skip_hostname_verification": true,
			}
			if tt.timeout != nil {
				body["timeout"] = tt.timeout
			}
			payload, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}

			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			testApp := app.New(logger, nil, "test")
			req := httptest.NewRequest(http.MethodPost, "/api/lookup/", bytes.NewReader(payload))
			recorder := httptest.NewRecorder()
			wrap(testApp, handleLookup).ServeHTTP(recorder, req)

			if recorder.Code != http.StatusOK {
				t.Fatalf("API status = %d, want 200; body: %s", recorder.Code, recorder.Body.String())
			}
			if !strings.Contains(recorder.Body.String(), "192.0.2.53") {
				t.Fatalf("API response missing DoQ answer: %s", recorder.Body.String())
			}
			var response struct {
				Data []resolvers.Response `json:"data"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if len(response.Data) != 1 || response.Data[0].Status != "NOERROR" || response.Data[0].Nameserver != strings.TrimPrefix(nameserver, "quic://") {
				t.Fatalf("API response missing DoQ status or nameserver: %s", recorder.Body.String())
			}
		})
	}
}

func TestHandleLookupRejectsInvalidResolverConfiguration(t *testing.T) {
	tests := []struct {
		name       string
		payload    map[string]any
		wantReason string
	}{
		{
			name: "HTTP3 without DoH nameserver",
			payload: map[string]any{
				"query":       []string{"example.test"},
				"nameservers": []string{"127.0.0.1"},
				"http3":       true,
			},
			wantReason: "HTTP/3 requires at least one HTTPS (DoH) nameserver",
		},
		{
			name: "unsupported nameserver scheme",
			payload: map[string]any{
				"query":       []string{"example.test"},
				"nameservers": []string{"ftp://resolver.test"},
			},
			wantReason: "error parsing nameserver: ftp://resolver.test",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload, err := json.Marshal(tt.payload)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			testApp := app.New(logger, nil, "test")
			req := httptest.NewRequest(http.MethodPost, "/api/lookup/", bytes.NewReader(payload))
			recorder := httptest.NewRecorder()
			wrap(testApp, handleLookup).ServeHTTP(recorder, req)

			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("API status = %d, want 400; body: %s", recorder.Code, recorder.Body.String())
			}
			if !strings.Contains(recorder.Body.String(), tt.wantReason) {
				t.Fatalf("API response missing %q: %s", tt.wantReason, recorder.Body.String())
			}
		})
	}
}

func TestSendNameserverLoadErrorClassification(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantBody   string
		hiddenBody string
	}{
		{
			name:       "system resolver failure",
			err:        fmt.Errorf("%w: permission denied reading /private/system/resolvers", app.ErrSystemNameservers),
			wantStatus: http.StatusInternalServerError,
			wantBody:   systemNameserverErrorMessage,
			hiddenBody: "/private/system/resolvers",
		},
		{
			name:       "client validation failure",
			err:        errors.New("error parsing nameserver: ftp://resolver.test"),
			wantStatus: http.StatusBadRequest,
			wantBody:   "error parsing nameserver: ftp://resolver.test",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			sendNameserverLoadError(recorder, tt.err)

			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
			if !strings.Contains(recorder.Body.String(), tt.wantBody) {
				t.Fatalf("body missing %q: %s", tt.wantBody, recorder.Body.String())
			}
			if tt.hiddenBody != "" && strings.Contains(recorder.Body.String(), tt.hiddenBody) {
				t.Fatalf("body leaks system error detail %q: %s", tt.hiddenBody, recorder.Body.String())
			}
		})
	}
}

func TestHandleLookupRejectsInvalidRecordType(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	application := app.New(logger, nil, "test")
	handler := wrap(application, handleLookup)

	req := httptest.NewRequest(http.MethodPost, "/api/lookup/", strings.NewReader(`{
		"query": ["example.test"],
		"type": ["TYPE0"]
	}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "reserved and cannot be used in a question") {
		t.Fatalf("body missing record-type validation error: %s", recorder.Body.String())
	}
}

func startRecordingUDPDNSServer(t *testing.T) (string, <-chan *dns.Msg) {
	t.Helper()

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket: %v", err)
	}

	received := make(chan *dns.Msg, 4)
	ready := make(chan struct{})
	server := &dns.Server{
		PacketConn:        pc,
		NotifyStartedFunc: func() { close(ready) },
		Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
			received <- r.Copy()
			resp := new(dns.Msg)
			resp.SetReply(r)
			for _, q := range r.Question {
				if q.Qtype != dns.TypeA {
					continue
				}
				rr, err := dns.NewRR(fmt.Sprintf("%s 60 IN A 192.0.2.42", q.Name))
				if err == nil {
					resp.Answer = append(resp.Answer, rr)
				}
			}
			_ = w.WriteMsg(resp)
		}),
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.ActivateAndServe() }()
	select {
	case <-ready:
	case err := <-serveErr:
		t.Fatalf("DNS test server failed to start: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for DNS test server to start")
	}

	t.Cleanup(func() {
		_ = server.Shutdown()
		select {
		case err := <-serveErr:
			if err != nil {
				t.Errorf("DNS test server exited with error: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("timed out waiting for DNS test server shutdown")
		}
	})

	return pc.LocalAddr().String(), received
}

func TestHandleLookupRecursionDesiredFlag(t *testing.T) {
	addr, received := startRecordingUDPDNSServer(t)

	tests := []struct {
		name   string
		flags  map[string]any
		wantRD bool
		wantAD bool
	}{
		{
			name:   "rd omitted with no other flags defaults to true",
			flags:  map[string]any{},
			wantRD: true,
		},
		{
			name: "explicit rd false with all other flags false stays false",
			flags: map[string]any{
				"rd": false,
				"aa": false,
				"ad": false,
				"cd": false,
				"z":  false,
				"do": false,
			},
			wantRD: false,
		},
		{
			name: "explicit rd true stays true",
			flags: map[string]any{
				"rd": true,
				"aa": false,
				"ad": false,
				"cd": false,
				"z":  false,
				"do": false,
			},
			wantRD: true,
		},
		{
			name: "explicit rd false with ad true stays false",
			flags: map[string]any{
				"rd": false,
				"ad": true,
			},
			wantRD: false,
			wantAD: true,
		},
		{
			name: "rd omitted with ad true defaults to true",
			flags: map[string]any{
				"ad": true,
			},
			wantRD: true,
			wantAD: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := map[string]any{
				"query":       []string{"example.test."},
				"type":        []string{"A"},
				"nameservers": []string{addr},
				"timeout":     2,
			}
			for k, v := range tt.flags {
				body[k] = v
			}

			payload, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}

			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			testApp := app.New(logger, nil, "test")
			req := httptest.NewRequest(http.MethodPost, "/api/lookup/", bytes.NewReader(payload))
			recorder := httptest.NewRecorder()
			wrap(testApp, handleLookup).ServeHTTP(recorder, req)

			if recorder.Code != http.StatusOK {
				t.Fatalf("API status = %d, want 200; body: %s", recorder.Code, recorder.Body.String())
			}

			select {
			case msg := <-received:
				if msg.RecursionDesired != tt.wantRD {
					t.Fatalf("outgoing DNS RD = %v, want %v", msg.RecursionDesired, tt.wantRD)
				}
				if msg.AuthenticatedData != tt.wantAD {
					t.Fatalf("outgoing DNS AD = %v, want %v", msg.AuthenticatedData, tt.wantAD)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for DNS query")
			}
		})
	}
}

func TestHandleLookupValidatesECS(t *testing.T) {
	addr, received := startRecordingUDPDNSServer(t)

	tests := []struct {
		name       string
		ecs        any
		wantStatus int
		wantSubnet string
	}{
		{name: "omitted", wantStatus: http.StatusOK},
		{name: "empty", ecs: "", wantStatus: http.StatusOK},
		{name: "IPv4 subnet", ecs: "192.0.2.0/24", wantStatus: http.StatusOK, wantSubnet: "192.0.2.0/24"},
		{name: "IPv6 subnet", ecs: "2001:db8::/32", wantStatus: http.StatusOK, wantSubnet: "2001:db8::/32"},
		{name: "not a subnet", ecs: "foo", wantStatus: http.StatusBadRequest},
		{name: "missing prefix length", ecs: "192.0.2.0", wantStatus: http.StatusBadRequest},
		{name: "IPv4 prefix too long", ecs: "192.0.2.0/33", wantStatus: http.StatusBadRequest},
		{name: "IPv6 prefix too long", ecs: "2001:db8::/129", wantStatus: http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := map[string]any{
				"query":       []string{"example.test."},
				"type":        []string{"A"},
				"nameservers": []string{addr},
				"timeout":     2,
			}
			if tt.ecs != nil {
				body["ecs"] = tt.ecs
			}
			payload, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}

			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			testApp := app.New(logger, nil, "test")
			req := httptest.NewRequest(http.MethodPost, "/api/lookup/", bytes.NewReader(payload))
			recorder := httptest.NewRecorder()
			wrap(testApp, handleLookup).ServeHTTP(recorder, req)

			// The server records a query before it answers, so any query sent
			// for this request is already in the channel.
			var sent *dns.Msg
			select {
			case sent = <-received:
			default:
			}

			if recorder.Code != tt.wantStatus {
				t.Fatalf("API status = %d, want %d; body: %s", recorder.Code, tt.wantStatus, recorder.Body.String())
			}
			if tt.wantStatus != http.StatusOK {
				if !strings.Contains(recorder.Body.String(), "invalid ecs: ") {
					t.Fatalf("body missing ECS validation error: %s", recorder.Body.String())
				}
				if sent != nil {
					t.Fatalf("a query was sent for an invalid ecs value: %v", sent)
				}
				return
			}
			if sent == nil {
				t.Fatal("no query reached the nameserver")
			}
			gotSubnet := ""
			if opt := sent.IsEdns0(); opt != nil {
				for _, option := range opt.Option {
					if subnet, ok := option.(*dns.EDNS0_SUBNET); ok {
						gotSubnet = fmt.Sprintf("%s/%d", subnet.Address, subnet.SourceNetmask)
					}
				}
			}
			if gotSubnet != tt.wantSubnet {
				t.Fatalf("client subnet on the wire = %q, want %q", gotSubnet, tt.wantSubnet)
			}
		})
	}
}
