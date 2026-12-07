package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jsdelivr/globalping-go"
	"github.com/mr-karan/doggo/pkg/models"
)

type stubGlobalpingClient struct {
	globalping.Client
	request *globalping.MeasurementCreate
}

func (c *stubGlobalpingClient) CreateMeasurement(_ context.Context, req *globalping.MeasurementCreate) (*globalping.MeasurementCreateResponse, error) {
	c.request = req
	return &globalping.MeasurementCreateResponse{ID: "test-id"}, nil
}

func (c *stubGlobalpingClient) AwaitMeasurement(_ context.Context, _ string) (*globalping.Measurement, error) {
	return &globalping.Measurement{Status: globalping.MeasurementStatusFinished}, nil
}

func TestGlobalpingMeasurementRequiresTarget(t *testing.T) {
	a := &App{}

	if _, err := a.GlobalpingMeasurement(); !errors.Is(err, ErrGlobalpingTargetRequired) {
		t.Fatalf("GlobalpingMeasurement() error = %v, want %v", err, ErrGlobalpingTargetRequired)
	}
}

func TestParseGlobalpingResolver(t *testing.T) {
	tests := []struct {
		name         string
		nameservers  []string
		wantHost     string
		wantPort     int
		wantProtocol string
		wantErr      string
	}{
		{
			name:         "no nameserver uses defaults",
			nameservers:  nil,
			wantHost:     "",
			wantPort:     53,
			wantProtocol: "udp",
		},
		{
			name:         "bare IPv4",
			nameservers:  []string{"1.1.1.1"},
			wantHost:     "1.1.1.1",
			wantPort:     53,
			wantProtocol: "udp",
		},
		{
			name:         "bare hostname",
			nameservers:  []string{"dns.google"},
			wantHost:     "dns.google",
			wantPort:     53,
			wantProtocol: "udp",
		},
		{
			name:         "bare IPv4 with custom port",
			nameservers:  []string{"1.1.1.1:5353"},
			wantHost:     "1.1.1.1",
			wantPort:     5353,
			wantProtocol: "udp",
		},
		{
			name:         "bare IPv6",
			nameservers:  []string{"2606:4700:4700::1111"},
			wantHost:     "2606:4700:4700::1111",
			wantPort:     53,
			wantProtocol: "udp",
		},
		{
			name:         "bracketed IPv6 with port",
			nameservers:  []string{"[2606:4700:4700::1111]:5353"},
			wantHost:     "2606:4700:4700::1111",
			wantPort:     5353,
			wantProtocol: "udp",
		},
		{
			name:         "explicit udp with port 853",
			nameservers:  []string{"udp://1.1.1.1:853"},
			wantHost:     "1.1.1.1",
			wantPort:     853,
			wantProtocol: "udp",
		},
		{
			name:         "explicit tcp default port",
			nameservers:  []string{"tcp://1.1.1.1"},
			wantHost:     "1.1.1.1",
			wantPort:     53,
			wantProtocol: "tcp",
		},
		{
			name:         "explicit tcp with IPv6 and port",
			nameservers:  []string{"tcp://[2606:4700:4700::1111]:5353"},
			wantHost:     "2606:4700:4700::1111",
			wantPort:     5353,
			wantProtocol: "tcp",
		},
		{
			name:        "multiple resolvers rejected",
			nameservers: []string{"1.1.1.1", "8.8.8.8"},
			wantErr:     "only one resolver is allowed for globalping",
		},
		{
			name:        "DoH URL rejected as unsupported transport",
			nameservers: []string{"https://1.1.1.1/dns-query"},
			wantErr:     "globalping supports only UDP and TCP resolvers",
		},
		{
			name:        "DoT URL rejected as unsupported transport",
			nameservers: []string{"tls://1.1.1.1"},
			wantErr:     "globalping supports only UDP and TCP resolvers",
		},
		{
			name:        "bare port 853 inferred as DoT and rejected",
			nameservers: []string{"1.1.1.1:853"},
			wantErr:     "globalping supports only UDP and TCP resolvers",
		},
		{
			name:        "DoQ URL rejected as unsupported transport",
			nameservers: []string{"quic://dns.adguard-dns.com:853"},
			wantErr:     "globalping supports only UDP and TCP resolvers",
		},
		{
			name:        "unsupported scheme rejected",
			nameservers: []string{"ftp://1.1.1.1"},
			wantErr:     "unsupported protocol: ftp",
		},
		{
			name:        "path in UDP resolver rejected",
			nameservers: []string{"udp://1.1.1.1/dns-query"},
			wantErr:     "globalping resolver must contain only a host and optional port",
		},
		{
			name:        "userinfo in resolver rejected",
			nameservers: []string{"tcp://user@1.1.1.1:53"},
			wantErr:     "globalping resolver must contain only a host and optional port",
		},
		{
			name:        "empty host rejected",
			nameservers: []string{"udp://"},
			wantErr:     "globalping resolver host is required",
		},
		{
			name:        "empty string rejected",
			nameservers: []string{""},
			wantErr:     "globalping resolver host is required",
		},
		{
			name:        "port zero rejected",
			nameservers: []string{"1.1.1.1:0"},
			wantErr:     "invalid globalping resolver port",
		},
		{
			name:        "port out of range rejected",
			nameservers: []string{"1.1.1.1:65536"},
			wantErr:     "invalid globalping resolver port",
		},
		{
			name:        "non-numeric port rejected",
			nameservers: []string{"1.1.1.1:abc"},
			wantErr:     "invalid port",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host, port, protocol, err := parseGlobalpingResolver(tt.nameservers)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("parseGlobalpingResolver(%v) error = nil, want containing %q", tt.nameservers, tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("parseGlobalpingResolver(%v) error = %q, want containing %q", tt.nameservers, err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseGlobalpingResolver(%v) unexpected error: %v", tt.nameservers, err)
			}
			if host != tt.wantHost || port != tt.wantPort || protocol != tt.wantProtocol {
				t.Fatalf("parseGlobalpingResolver(%v) = (%q, %d, %q), want (%q, %d, %q)",
					tt.nameservers, host, port, protocol, tt.wantHost, tt.wantPort, tt.wantProtocol)
			}
		})
	}
}

func TestGlobalpingMeasurementPreservesBareResolver(t *testing.T) {
	client := &stubGlobalpingClient{}
	a := &App{
		QueryFlags: models.QueryFlags{
			QNames:      []string{"example.com"},
			Nameservers: []string{"1.1.1.1"},
			GPFrom:      "Germany",
			GPLimit:     1,
		},
		globalping: client,
	}

	if _, err := a.GlobalpingMeasurement(); err != nil {
		t.Fatalf("GlobalpingMeasurement() unexpected error: %v", err)
	}
	if client.request == nil || client.request.Options == nil {
		t.Fatalf("expected MeasurementOptions in request, got %+v", client.request)
	}
	if got := client.request.Options.Resolver; got != "1.1.1.1" {
		t.Fatalf("Options.Resolver = %q, want 1.1.1.1", got)
	}
	if got := client.request.Options.Port; got != 53 {
		t.Fatalf("Options.Port = %d, want 53", got)
	}
	if got := client.request.Options.Protocol; got != "udp" {
		t.Fatalf("Options.Protocol = %q, want udp", got)
	}
}
