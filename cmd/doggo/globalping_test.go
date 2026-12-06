package main

import (
	"io"
	"log/slog"
	"testing"

	"github.com/jsdelivr/globalping-go"
	"github.com/mr-karan/doggo/internal/app"
)

func TestGlobalpingCLIResolverRequest(t *testing.T) {
	isolateConfigEnv(t)
	tests := []struct {
		name     string
		args     []string
		resolver string
		port     uint16
		protocol string
	}{
		{"positional IPv4", []string{"@1.1.1.1"}, "1.1.1.1", 53, "udp"},
		{"nameserver flag", []string{"--nameserver", "resolver.example:5353"}, "resolver.example", 5353, "udp"},
		{"positional IPv6", []string{"@2001:db8::53"}, "2001:db8::53", 53, "udp"},
		{"explicit UDP", []string{"@udp://1.1.1.1"}, "1.1.1.1", 53, "udp"},
		{"explicit TCP", []string{"@tcp://1.1.1.1:5353"}, "1.1.1.1", 5353, "tcp"},
		{"no resolver", nil, "", 53, "udp"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--config", "", "example.com", "--gp-from", "Germany"}, tc.args...)
			k, f := loadTestConfigFull(t, args...)
			client := &recordingGlobalpingClient{}
			a := app.New(slog.New(slog.NewTextHandler(io.Discard, nil)), client, "test")
			if err := k.Unmarshal("", &a.QueryFlags); err != nil {
				t.Fatal(err)
			}
			if err := loadNameservers(&a, k, f); err != nil {
				t.Fatal(err)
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
			locations, ok := client.request.Locations.(globalping.LocationOptions)
			if client.request.Target != "example.com" || !ok || len(locations) != 1 || locations[0].Magic != "Germany" {
				t.Errorf("request target or location changed: %+v", client.request)
			}
		})
	}
}
