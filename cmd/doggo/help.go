package main

import (
	"os"
	"text/template"

	"github.com/fatih/color"
)

// appHelpTextTemplate is the text/template to customise the Help output.
var appHelpTextTemplate = `{{ "NAME" | color "" "heading" }}:
  {{ .Name | color "green" "bold" }} 🐶 {{ .Description }}

{{ "USAGE" | color "" "heading" }}:
  {{ .Name | color "green" "bold" }} [--] {{ "[query options]" | color "yellow" "" }} {{ "[arguments...]" | color "cyan" "" }}

{{ "VERSION" | color "" "heading" }}:
  {{ .Version | color "red" "" }} - {{ .Date | color "red" "" }}

{{ "EXAMPLES" | color "" "heading" }}:
  {{- range $example := .Examples }}
  {{ $.Name | color "green" "bold" }} {{ printf "%-40s" $example.Command | color "cyan" "" }}{{ $example.Description }}
  {{- end }}

{{ "FREE FORM ARGUMENTS" | color "" "heading" }}:
  Supply hostnames, query types, and classes without flags. Example:
  {{ .Name | color "green" "bold" }} {{ "mrkaran.dev A @1.1.1.1" | color "cyan" "" }}

  Bare decimal arguments and TYPE<number> are record types. Use --query=65
  to query a numeric single-label hostname.

{{ "TRANSPORT OPTIONS" | color "" "heading" }}:
  Specify the protocol with a URL-type scheme.
  UDP is used if no scheme is specified.

  {{- range $opt := .TransportOptions }}
  {{ printf "%-12s" $opt.Scheme | color "yellow" "" }}{{ printf "%-68s" $opt.Example }}{{ $opt.Description | color "cyan" "" }}
  {{- end }}

{{ "SUBCOMMANDS" | color "" "heading" }}:
  {{- range $opt := .Subcommands }}
  {{ printf "%-30s" $opt.Flag | color "yellow" "" }}{{ $opt.Description }}
  {{- end }}

{{ "GENERAL OPTIONS" | color "" "heading" }}:
  {{- range $opt := .GeneralOptions }}
  {{ printf "%-30s" $opt.Flag | color "yellow" "" }}{{ $opt.Description }}
  {{- end }}

{{ "QUERY OPTIONS" | color "" "heading" }}:
  {{- range $opt := .QueryOptions }}
  {{ printf "%-30s" $opt.Flag | color "yellow" "" }}{{ $opt.Description }}
  {{- end }}

{{ "RESOLVER OPTIONS" | color "" "heading" }}:
  {{- range $opt := .ResolverOptions }}
  {{ printf "%-30s" $opt.Flag | color "yellow" "" }}{{ $opt.Description }}
  {{- end }}

{{ "QUERY FLAGS" | color "" "heading" }}:
  {{- range $flag := .QueryFlags }}
  {{ printf "%-30s" $flag.Flag | color "yellow" "" }}{{ $flag.Description }}
  {{- end }}

{{ "EDNS OPTIONS" | color "" "heading" }}:
  {{- range $opt := .EdnsOptions }}
  {{ printf "%-30s" $opt.Flag | color "yellow" "" }}{{ $opt.Description }}
  {{- end }}

{{ "OUTPUT OPTIONS" | color "" "heading" }}:
  {{- range $opt := .OutputOptions }}
  {{ printf "%-30s" $opt.Flag | color "yellow" "" }}{{ $opt.Description }}
  {{- end }}

{{ "GLOBALPING OPTIONS" | color "" "heading" }}:
  {{- range $opt := .GlobalPingOptions }}
  {{ printf "%-30s" $opt.Flag | color "yellow" "" }}{{ $opt.Description }}
  {{- end }}

{{ "CONFIGURATION" | color "" "heading" }}:
  Defaults for any long flag can be set via a TOML config file or environment
  variables. Precedence (lowest to highest):
  flag defaults < config file < environment variables < command line flags.

  {{ "Config file search order" | color "" "bold" }} (first match wins):
    1. --config=PATH
    2. DOGGO_CONFIG environment variable
    3. $XDG_CONFIG_HOME/doggo/config.toml (or the OS user config dir)
    4. ~/.doggo.toml

  {{ "Example config file" | color "" "bold" }}:
    strategy = "first"
    color    = false
    timeout  = "10s"

  {{ "Environment variables" | color "" "bold" }}: DOGGO_ + upper-cased flag name with "-" as "_".
  Example: DOGGO_STRATEGY=first, DOGGO_COLOR=false, DOGGO_NAMESERVER="1.1.1.1,9.9.9.9"
`

func renderCustomHelp() {
	type Option struct {
		Flag        string
		Description string
	}

	type Example struct {
		Command     string
		Description string
	}

	type TransportOption struct {
		Scheme      string
		Example     string
		Description string
	}

	helpTmplVars := map[string]interface{}{
		"Name":        "doggo",
		"Description": "DNS Client for Humans",
		"Version":     buildVersion,
		"Date":        buildDate,
		"Examples": []Example{
			{"mrkaran.dev", "Query a domain using defaults."},
			{"mrkaran.dev CNAME", "Query for a CNAME record."},
			{"example.com --trace", "Trace the delegation path from the root servers."},
			{"mrkaran.dev MX @9.9.9.9", "Uses a custom DNS resolver."},
			{"-q mrkaran.dev -t MX -n 1.1.1.1", "Using named arguments."},
			{"mrkaran.dev --aa --ad", "Query with Authoritative Answer and Authenticated Data flags set."},
			{"mrkaran.dev --cd --do", "Query with Checking Disabled and DNSSEC OK flags set."},
			{"mrkaran.dev --gp-from Germany", "Query using Globalping API from a specific location."},
			{"mrkaran.dev @https://dns.google/dns-query --http3", "Query a DoH nameserver over HTTP/3."},
		},
		"TransportOptions": []TransportOption{
			{"@udp://", "eg: @1.1.1.1", "initiates a UDP query to 1.1.1.1:53."},
			{"@tcp://", "eg: @tcp://1.1.1.1", "initiates a TCP query to 1.1.1.1:53."},
			{"@https://", "eg: @https://cloudflare-dns.com/dns-query", "initiates a DOH query to Cloudflare via DoH."},
			{"@tls://", "eg: @tls://1.1.1.1", "initiates a DoT query to 1.1.1.1:853."},
			{"@sdns://", "initiates a DNSCrypt or DoH query using a DNS stamp.", ""},
			{"@quic://", "initiates a DOQ query.", ""},
		},
		"Subcommands": []Option{
			{"completions [bash|zsh|fish]", "Generate the shell completion script for the specified shell."},
		},
		"GeneralOptions": []Option{
			{"--config=PATH", "Load defaults from a TOML config file. See CONFIGURATION below."},
			{"--version", "Show version of doggo."},
		},
		"QueryOptions": []Option{
			{"-q, --query=HOSTNAME", "Hostname to query the DNS records for (eg mrkaran.dev)."},
			{"-t, --type=TYPE", "DNS record type by name, number, or TYPE<number> (for example HTTPS, 65, or TYPE65)."},
			{"-n, --nameserver=ADDR", "Address of a specific nameserver to send queries to (9.9.9.9, 8.8.8.8 etc)."},
			{"-c, --class=CLASS", "Network class of the DNS record (IN, CH, HS etc)."},
			{"-x, --reverse", "Performs a DNS Lookup for an IPv4 or IPv6 address. Sets the query type and class to PTR and IN respectively."},
			{"--any", "Query all supported DNS record types (A, AAAA, CNAME, MX, NS, PTR, SOA, SRV, TXT, CAA)."},
			{"-A, --authoritative", "Find the domain's zone via SOA and query its delegated authoritative nameservers (the NS RRset). Honours --strategy to narrow the set."},
			{"--trace", "Trace the delegation path from the root servers to the authoritative answer. Asks exactly one question (default A/IN); an explicit nameserver only primes the root zone."},
		},
		"ResolverOptions": []Option{
			{"--strategy=STRATEGY", "Specify strategy to query nameservers. Options: all, random, first, internal (RFC 1918/ULA private IPs only)."},
			{"--ndots=INT", "Specify ndots parameter. Takes value from /etc/resolv.conf if using the system namesever or 1 otherwise."},
			{"--search", "Use the search list defined in resolv.conf. Defaults to true. Set --search=false to disable search list."},
			{"--timeout=DURATION", "Specify timeout for the resolver to return a response (e.g., 5s, 400ms, 1m)."},
			{"-4, --ipv4", "Use IPv4 only."},
			{"-6, --ipv6", "Use IPv6 only."},
			{"--http3", "Use HTTP/3 for HTTPS (DoH) nameservers. Requires at least one DoH nameserver."},
			{"--tls-hostname=HOSTNAME", "Provide a hostname for TLS certificate verification."},
			{"--skip-hostname-verification", "Skip TLS hostname verification for encrypted resolvers."},
			{"-b, --source=IP", "Bind queries to a local source IP address, like dig -b. A fixed source port is not supported because queries run concurrently. Not supported for DNSCrypt."},
		},
		"QueryFlags": []Option{
			{"--aa", "Set Authoritative Answer flag."},
			{"--ad", "Set Authenticated Data flag."},
			{"--cd", "Set Checking Disabled flag."},
			{"--rd", "Set Recursion Desired flag (default: true)."},
			{"--z", "Set Z flag (reserved for future use)."},
			{"--do", "Set DNSSEC OK flag."},
		},
		"EdnsOptions": []Option{
			{"--nsid", "Request Name Server Identifier (NSID) to identify the nameserver."},
			{"--cookie", "Send a DNS client cookie and show any cookie returned."},
			{"--padding", "Request EDNS padding for privacy. Helps mitigate traffic analysis attacks."},
			{"--ede", "Enable EDNS to receive Extended DNS Errors with detailed error information."},
			{"--ecs=SUBNET", "EDNS Client Subnet (e.g., '192.0.2.0/24' or '2001:db8::/32'). Send client subnet for geo-aware responses."},
			{"--bufsize=BYTES", "EDNS UDP buffer size in bytes (512-65535). Setting this enables EDNS even without other EDNS options. Default is 1232 when EDNS is enabled."},
		},
		"OutputOptions": []Option{
			{"-J, --json", "Format the output as JSON."},
			{"--short", "Short output format. Shows only the response section."},
			{"--color", "Defaults to true. Set --color=false to disable colored output."},
			{"--debug", "Enable debug logging."},
			{"--time", "Shows how long the response took from the server."},
		},
		"GlobalPingOptions": []Option{
			{"--gp-from=Germany", "Query using Globalping API from a specific location."},
			{"--gp-limit=INT", "Limit the number of probes to use from Globalping."},
		},
	}

	tmpl, err := template.New("help").Funcs(template.FuncMap{
		"color": func(clr string, format string, str string) string {
			formatter := color.New()
			switch clr {
			case "yellow":
				formatter = formatter.Add(color.FgYellow)
			case "red":
				formatter = formatter.Add(color.FgRed)
			case "cyan":
				formatter = formatter.Add(color.FgCyan)
			case "green":
				formatter = formatter.Add(color.FgGreen)
			}
			switch format {
			case "bold":
				formatter = formatter.Add(color.Bold)
			case "underline":
				formatter = formatter.Add(color.Underline)
			case "heading":
				formatter = formatter.Add(color.Bold, color.Underline)
			}
			return formatter.SprintFunc()(str)
		},
	}).Parse(appHelpTextTemplate)
	if err != nil {
		panic(err)
	}
	err = tmpl.Execute(color.Output, helpTmplVars)
	if err != nil {
		panic(err)
	}
	os.Exit(0)
}
