package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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

func TestOutputGlobalpingFailedResults(t *testing.T) {
	probe := func(city string, result globalping.ProbeResult) globalping.ProbeMeasurement {
		return globalping.ProbeMeasurement{
			Probe:  globalping.ProbeDetails{City: city, Country: "DE", Continent: "EU", Network: "Net", ASN: 1},
			Result: result,
		}
	}
	m := &globalping.Measurement{
		Status: globalping.MeasurementStatusFinished,
		Results: []globalping.ProbeMeasurement{
			probe("Finished", globalping.ProbeResult{
				Status:     globalping.TestStatusFinished,
				Resolver:   "1.1.1.1",
				AnswersRaw: json.RawMessage(`[{"name":"example.com.","type":"A","class":"IN","ttl":60,"value":"192.0.2.1"}]`),
			}),
			probe("Target", globalping.ProbeResult{Status: globalping.TestStatusFailed, FailureSource: globalping.FailureSourceTarget, RawOutput: "target failed\n"}),
			probe("Resolver", globalping.ProbeResult{Status: globalping.TestStatusFailed, FailureSource: globalping.FailureSourceResolver, RawOutput: "resolver failed"}),
			probe("Internal", globalping.ProbeResult{Status: globalping.TestStatusFailed, FailureSource: globalping.FailureSourceInternal, RawOutput: "internal failed"}),
			probe("Unknown", globalping.ProbeResult{Status: globalping.TestStatusFailed, FailureSource: "other", RawOutput: "unknown failed"}),
			probe("Missing", globalping.ProbeResult{Status: globalping.TestStatusFailed, RawOutput: "missing failed"}),
			probe("Offline", globalping.ProbeResult{Status: globalping.TestStatusOffline, FailureSource: globalping.FailureSourceTarget, RawOutput: "probe offline"}),
		},
	}
	rows := []struct{ location, table, short string }{
		{"Finished, DE, EU, Net (AS1)", "example.com. A IN 60s 192.0.2.1 1.1.1.1", "192.0.2.1"},
		{"Target, DE, EU, Net (AS1)", "Target error", "Target error"},
		{"Resolver, DE, EU, Net (AS1)", "Resolver error", "Resolver error"},
		{"Internal, DE, EU, Net (AS1)", "Internal error", "Internal error"},
		{"Unknown, DE, EU, Net (AS1)", "Error", "Error"},
		{"Missing, DE, EU, Net (AS1)", "Error", "Error"},
		{"Offline, DE, EU, Net (AS1)", "Probe offline", "Probe offline"},
	}
	wantTable := []string{"LOCATION NAME TYPE CLASS TTL ADDRESS NAMESERVER"}
	var wantShort strings.Builder
	for _, row := range rows {
		wantTable = append(wantTable, row.location, row.table)
		wantShort.WriteString(row.location + "\n" + row.short + "\n")
	}
	a := &App{}

	var err error
	table := captureColorOutput(t, func() { err = a.OutputGlobalping(m) })
	if err != nil {
		t.Fatalf("OutputGlobalping() error = %v", err)
	}
	var gotTable []string
	for _, line := range strings.Split(strings.TrimSpace(table), "\n") {
		gotTable = append(gotTable, strings.Join(strings.Fields(line), " "))
	}
	if !slices.Equal(gotTable, wantTable) {
		t.Errorf("table output =\n%s\nwant rows:\n%s", table, strings.Join(wantTable, "\n"))
	}

	short := captureStdout(t, func() { err = a.OutputGlobalpingShort(m) })
	if err != nil {
		t.Fatalf("OutputGlobalpingShort() error = %v", err)
	}
	if short != wantShort.String() {
		t.Errorf("short output =\n%s\nwant:\n%s", short, wantShort.String())
	}

	out := captureStdout(t, func() { err = a.OutputGlobalpingJSON(m) })
	if err != nil {
		t.Fatalf("OutputGlobalpingJSON() error = %v", err)
	}
	var got struct {
		Responses []map[string]any `json:"responses"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("json.Unmarshal() error = %v\n%s", err, out)
	}
	want := []map[string]any{
		{"status": nil, "failure_source": nil, "error": nil},
		{"status": "failed", "failure_source": "target", "error": "target failed"},
		{"status": "failed", "failure_source": "resolver", "error": "resolver failed"},
		{"status": "failed", "failure_source": "internal", "error": "internal failed"},
		{"status": "failed", "failure_source": "other", "error": "unknown failed"},
		{"status": "failed", "failure_source": nil, "error": "missing failed"},
		{"status": "offline", "failure_source": nil, "error": "probe offline"},
	}
	if len(got.Responses) != len(want) {
		t.Fatalf("got %d responses, want %d", len(got.Responses), len(want))
	}
	for i, fields := range want {
		for key, value := range fields {
			if got.Responses[i][key] != value {
				t.Errorf("responses[%d][%q] = %v, want %v", i, key, got.Responses[i][key], value)
			}
		}
	}
	if answers, _ := got.Responses[0]["answers"].([]any); len(answers) != 1 {
		t.Errorf("finished response answers = %v, want 1 answer", got.Responses[0]["answers"])
	}
}
