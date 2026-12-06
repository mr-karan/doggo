package app

import (
	"context"
	"errors"
	"testing"

	"github.com/jsdelivr/globalping-go"
	"github.com/mr-karan/doggo/pkg/models"
)

func TestGlobalpingMeasurementRequiresTarget(t *testing.T) {
	a := &App{}

	if _, err := a.GlobalpingMeasurement(); !errors.Is(err, ErrGlobalpingTargetRequired) {
		t.Fatalf("GlobalpingMeasurement() error = %v, want %v", err, ErrGlobalpingTargetRequired)
	}
}

type recordingGlobalpingClient struct {
	globalping.Client
	request *globalping.MeasurementCreate
}

func (c *recordingGlobalpingClient) CreateMeasurement(_ context.Context, request *globalping.MeasurementCreate) (*globalping.MeasurementCreateResponse, error) {
	c.request = request
	return &globalping.MeasurementCreateResponse{ID: "test"}, nil
}

func (c *recordingGlobalpingClient) AwaitMeasurement(_ context.Context, _ string) (*globalping.Measurement, error) {
	return &globalping.Measurement{Status: globalping.MeasurementStatusFinished}, nil
}

func TestGlobalpingMeasurementResolver(t *testing.T) {
	tests := []struct {
		name     string
		servers  []string
		resolver string
		port     uint16
		protocol string
	}{
		{"no resolver", nil, "", 53, "udp"},
		{"bare IPv4", []string{"1.1.1.1"}, "1.1.1.1", 53, "udp"},
		{"bare hostname", []string{"resolver.example"}, "resolver.example", 53, "udp"},
		{"bare IPv6", []string{"2001:db8::53"}, "2001:db8::53", 53, "udp"},
		{"bracketed IPv6", []string{"[2001:db8::53]"}, "2001:db8::53", 53, "udp"},
		{"IPv4 custom port", []string{"1.1.1.1:5353"}, "1.1.1.1", 5353, "udp"},
		{"hostname custom port", []string{"resolver.example:5353"}, "resolver.example", 5353, "udp"},
		{"IPv6 custom port", []string{"[2001:db8::53]:5353"}, "2001:db8::53", 5353, "udp"},
		{"explicit UDP", []string{"udp://1.1.1.1"}, "1.1.1.1", 53, "udp"},
		{"explicit TCP", []string{"tcp://resolver.example"}, "resolver.example", 53, "tcp"},
		{"TCP IPv6 custom port", []string{"tcp://[2001:db8::53]:5353"}, "2001:db8::53", 5353, "tcp"},
		{"explicit UDP port 853", []string{"udp://1.1.1.1:853"}, "1.1.1.1", 853, "udp"},
		{"maximum port", []string{"udp://1.1.1.1:65535"}, "1.1.1.1", 65535, "udp"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := &recordingGlobalpingClient{}
			a := &App{
				QueryFlags: models.QueryFlags{
					QNames:      []string{"example.com"},
					Nameservers: tc.servers,
				},
				globalping: client,
			}
			if _, err := a.GlobalpingMeasurement(); err != nil {
				t.Fatalf("GlobalpingMeasurement() error = %v", err)
			}
			if client.request == nil || client.request.Options == nil {
				t.Fatalf("missing request options: %+v", client.request)
			}
			got := client.request.Options
			if got.Resolver != tc.resolver || got.Port != tc.port || got.Protocol != tc.protocol {
				t.Errorf("request resolver=%q port=%d protocol=%q, want resolver=%q port=%d protocol=%q",
					got.Resolver, got.Port, got.Protocol, tc.resolver, tc.port, tc.protocol)
			}
		})
	}
}

func TestGlobalpingMeasurementRejectsInvalidResolver(t *testing.T) {
	tests := []struct {
		name    string
		servers []string
	}{
		{"multiple resolvers", []string{"1.1.1.1", "8.8.8.8"}},
		{"empty resolver", []string{""}},
		{"missing host", []string{"udp://"}},
		{"port without host", []string{"udp://:53"}},
		{"TLS", []string{"tls://1.1.1.1"}},
		{"HTTPS", []string{"https://resolver.example/dns-query"}},
		{"QUIC", []string{"quic://1.1.1.1"}},
		{"unknown transport", []string{"ftp://resolver.example"}},
		{"inferred TLS IPv4", []string{"1.1.1.1:853"}},
		{"inferred TLS hostname", []string{"resolver.example:853"}},
		{"inferred TLS IPv6", []string{"[2001:db8::53]:853"}},
		{"malformed escape", []string{"udp://%zz"}},
		{"unclosed IPv6 bracket", []string{"udp://[2001:db8::53"}},
		{"nonnumeric port", []string{"udp://1.1.1.1:bad"}},
		{"zero port", []string{"udp://1.1.1.1:0"}},
		{"overflow port", []string{"udp://1.1.1.1:65536"}},
		{"UDP path", []string{"udp://resolver.example/dns-query"}},
		{"UDP userinfo", []string{"udp://user@resolver.example"}},
		{"UDP query", []string{"udp://resolver.example?port=5353"}},
		{"UDP empty query", []string{"udp://resolver.example?"}},
		{"UDP fragment", []string{"udp://resolver.example#dns"}},
		{"UDP empty fragment", []string{"udp://resolver.example#"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := &recordingGlobalpingClient{}
			a := &App{
				QueryFlags: models.QueryFlags{
					QNames:      []string{"example.com"},
					Nameservers: tc.servers,
				},
				globalping: client,
			}
			if _, err := a.GlobalpingMeasurement(); err == nil {
				t.Errorf("GlobalpingMeasurement() accepted invalid resolver %q", tc.servers)
			}
			if client.request != nil {
				t.Errorf("invalid resolver reached CreateMeasurement: %+v", client.request.Options)
			}
		})
	}
}

func TestGlobalpingMeasurementRejectsIPResolverWithIPVersion(t *testing.T) {
	for _, server := range []string{"1.1.1.1", "2001:db8::53", "udp://1.1.1.1", "tcp://[2001:db8::53]"} {
		for _, ipv6 := range []bool{false, true} {
			version := "IPv4"
			if ipv6 {
				version = "IPv6"
			}
			t.Run(server+"/"+version, func(t *testing.T) {
				client := &recordingGlobalpingClient{}
				a := &App{
					QueryFlags: models.QueryFlags{
						QNames:      []string{"example.com"},
						Nameservers: []string{server},
						UseIPv4:     !ipv6,
						UseIPv6:     ipv6,
					},
					globalping: client,
				}
				if _, err := a.GlobalpingMeasurement(); !errors.Is(err, ErrResolverIPVersionNotAllowed) {
					t.Errorf("GlobalpingMeasurement() error = %v, want %v", err, ErrResolverIPVersionNotAllowed)
				}
				if client.request != nil {
					t.Errorf("IP resolver with IP version reached CreateMeasurement: %+v", client.request.Options)
				}
			})
		}
	}
}
