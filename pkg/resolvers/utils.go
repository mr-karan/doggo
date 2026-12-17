package resolvers

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/miekg/dns"
	"github.com/mr-karan/doggo/pkg/models"
	"golang.org/x/net/idna"
)

// QueryFlags represents the various DNS query flags
type QueryFlags struct {
	AA bool // Authoritative Answer
	AD bool // Authenticated Data
	CD bool // Checking Disabled
	RD bool // Recursion Desired
	Z  bool // Reserved for future use
	DO bool // DNSSEC OK

	// EDNS0 options
	NSID    bool   // Request Name Server Identifier
	Cookie  bool   // Request DNS Cookie
	Padding bool   // Request EDNS padding for privacy
	EDE     bool   // Enable EDNS to receive Extended DNS Errors
	ECS     string // EDNS Client Subnet (e.g., "192.0.2.0/24" or "2001:db8::/32")
	Bufsize uint16 // EDNS UDP buffer size (default: 1232 when EDNS enabled)
}

// prepareMessages takes a  DNS Question and returns the
// corresponding DNS messages for the same.
func prepareMessages(q dns.Question, flags QueryFlags, ndots int, searchList []string) []dns.Msg {
	var (
		possibleQNames = constructPossibleQuestions(q.Name, ndots, searchList)
		messages       = make([]dns.Msg, 0, len(possibleQNames))
	)

	for _, qName := range possibleQNames {
		msg := dns.Msg{}
		// generate a random id for the transaction.
		msg.Id = dns.Id()

		// Set query flags
		msg.RecursionDesired = flags.RD
		msg.AuthenticatedData = flags.AD
		msg.CheckingDisabled = flags.CD
		msg.Authoritative = flags.AA
		msg.Zero = flags.Z

		// Set EDNS0 if any EDNS options are requested
		if flags.DO || flags.NSID || flags.Cookie || flags.Padding || flags.EDE || flags.ECS != "" || flags.Bufsize > 0 {
			bufsize := flags.Bufsize
			if bufsize == 0 {
				bufsize = 1232
			}
			msg.SetEdns0(bufsize, flags.DO)
			// RFC 8914 defines EDE as response information, not a request
			// payload. The OPT record itself allows the server to return EDE.

			// Add EDNS0 options
			opt := msg.IsEdns0()
			if opt != nil {
				if flags.NSID {
					nsid := &dns.EDNS0_NSID{}
					opt.Option = append(opt.Option, nsid)
				}

				if flags.Cookie {
					opt.Option = append(opt.Option, newCookieOption())
				}

				if flags.Padding {
					padding := &dns.EDNS0_PADDING{
						Padding: make([]byte, 128), // Standard padding size
					}
					opt.Option = append(opt.Option, padding)
				}

				if flags.ECS != "" {
					subnet, err := ParseECS(flags.ECS)
					if err == nil {
						opt.Option = append(opt.Option, subnet)
					}
				}
			}
		}

		// It's recommended to only send 1 question for 1 DNS message.
		msg.Question = []dns.Question{{
			Name:   qName,
			Qtype:  q.Qtype,
			Qclass: q.Qclass,
		}}
		messages = append(messages, msg)
	}

	return messages
}

// newCookieOption returns a COOKIE option with a new random Client Cookie of
// 8 bytes, the length RFC 7873 requires.
func newCookieOption() *dns.EDNS0_COOKIE {
	cookie := make([]byte, 8)
	_, _ = rand.Read(cookie) // never returns an error
	return &dns.EDNS0_COOKIE{Code: dns.EDNS0COOKIE, Cookie: hex.EncodeToString(cookie)}
}

// NameList returns all of the names that should be queried based on the
// config. It is based off of go's net/dns name building, but it does not
// check the length of the resulting names.
// NOTE: It is taken from `miekg/dns/clientconfig.go: func (c *ClientConfig) NameList`
// and slightly modified.
func constructPossibleQuestions(name string, ndots int, searchList []string) []string {
	// if this domain is already fully qualified, no append needed.
	if dns.IsFqdn(name) {
		return []string{name}
	}

	// Check to see if the name has more labels than Ndots. Do this before making
	// the domain fully qualified.
	hasNdots := dns.CountLabel(name) > ndots
	// Make the domain fully qualified.
	name = dns.Fqdn(name)

	// Make a list of names based off search.
	names := []string{}

	// If name has enough dots, try that first.
	if hasNdots {
		names = appendQuestionName(names, name)
	}
	for _, s := range searchList {
		names = appendQuestionName(names, joinSearchDomain(name, s))
	}
	// If we didn't have enough dots, try after suffixes.
	if !hasNdots {
		names = appendQuestionName(names, name)
	}
	return names
}

func joinSearchDomain(name, searchDomain string) string {
	if searchDomain == "." {
		return name
	}

	return dns.Fqdn(strings.TrimSuffix(name, ".") + "." + strings.TrimSuffix(searchDomain, "."))
}

func appendQuestionName(names []string, name string) []string {
	for _, existing := range names {
		if existing == name {
			return names
		}
	}

	return append(names, name)
}

// toUnicodeDomain converts a punycode domain name to Unicode.
// If conversion fails, returns the original domain name.
func toUnicodeDomain(name string) string {
	unicodeName, err := idna.ToUnicode(name)
	if err != nil {
		// If conversion fails, return original name
		return name
	}
	return unicodeName
}

// ParseECS parses an EDNS Client Subnet string and returns an EDNS0_SUBNET option.
// Accepts formats like "192.0.2.0/24" or "2001:db8::/32".
func ParseECS(subnet string) (*dns.EDNS0_SUBNET, error) {
	// Parse the CIDR notation
	parts := strings.Split(subnet, "/")
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid ECS format: expected 'ip/prefix', got '%s'", subnet)
	}

	ip := strings.TrimSpace(parts[0])
	prefix := parts[1]

	// Parse the prefix length
	prefixLen, err := strconv.Atoi(prefix)
	if err != nil {
		return nil, fmt.Errorf("invalid prefix length: %s", prefix)
	}

	// Parse the IP address
	parsedIP := net.ParseIP(ip)
	if parsedIP == nil {
		return nil, fmt.Errorf("invalid IP address: %s", ip)
	}

	// Determine if it's IPv4 or IPv6
	family, maxPrefixLen := uint16(1), 32 // IPv4
	if parsedIP.To4() == nil {
		family, maxPrefixLen = 2, 128 // IPv6
	}
	if prefixLen < 0 || prefixLen > maxPrefixLen {
		return nil, fmt.Errorf("invalid prefix length: %s (must be 0-%d)", prefix, maxPrefixLen)
	}

	return &dns.EDNS0_SUBNET{
		Code:          dns.EDNS0SUBNET,
		Family:        family,
		SourceNetmask: uint8(prefixLen),
		SourceScope:   0,
		Address:       parsedIP,
	}, nil
}

// parseEdns extracts EDNS0 options from a DNS message.
func parseEdns(msg *dns.Msg) *EdnsInfo {
	opt := msg.IsEdns0()
	if opt == nil {
		return nil
	}

	edns := &EdnsInfo{
		UDPSize:  opt.UDPSize(),
		DNSSECOk: opt.Do(),
	}

	for _, option := range opt.Option {
		switch o := option.(type) {
		case *dns.EDNS0_NSID:
			// NSID is stored as hex string, decode and display as ASCII if printable
			nsidBytes, err := hex.DecodeString(o.Nsid)
			if err != nil {
				edns.NSID = o.Nsid // fallback to hex if decode fails
			} else {
				isPrintable := true
				for _, b := range nsidBytes {
					if b < 32 || b > 126 {
						isPrintable = false
						break
					}
				}
				if isPrintable && len(nsidBytes) > 0 {
					edns.NSID = string(nsidBytes)
				} else {
					edns.NSID = o.Nsid // keep as hex
				}
			}
		case *dns.EDNS0_COOKIE:
			edns.Cookie = o.Cookie
		case *dns.EDNS0_SUBNET:
			edns.Subnet = fmt.Sprintf("%s/%d", o.Address.String(), o.SourceNetmask)
			edns.SubnetScope = o.SourceScope
		case *dns.EDNS0_EDE:
			extendedErr := ExtendedError{
				Code:        o.InfoCode,
				Description: dns.ExtendedErrorCodeToString[o.InfoCode],
				ExtraText:   o.ExtraText,
			}
			edns.ExtendedErrors = append(edns.ExtendedErrors, extendedErr)

			// Preserve the original scalar field for JSON compatibility. It
			// represents the first EDE option when a response contains several;
			// ExtendedErrors contains the complete ordered set.
			if edns.ExtendedErr == "" {
				edns.ExtendedErr = fmt.Sprintf("Code: %d", o.InfoCode)
				if o.ExtraText != "" {
					edns.ExtendedErr += fmt.Sprintf(", Info: %s", o.ExtraText)
				}
			}
		}
	}

	return edns
}

// mergeEdnsInfo accumulates EDE options across search-list attempts. When the
// latest response carries EDNS metadata it becomes authoritative; otherwise
// the accumulated metadata is retained. The legacy scalar remains first-wins,
// while ExtendedErrors is the authoritative ordered representation.
func mergeEdnsInfo(accumulated, latest *EdnsInfo) *EdnsInfo {
	if latest == nil {
		return accumulated
	}

	merged := *latest
	errorCount := len(latest.ExtendedErrors)
	if accumulated != nil {
		errorCount += len(accumulated.ExtendedErrors)
	}
	merged.ExtendedErrors = make([]ExtendedError, 0, errorCount)
	if accumulated != nil {
		merged.ExtendedErr = accumulated.ExtendedErr
		merged.ExtendedErrors = append(merged.ExtendedErrors, accumulated.ExtendedErrors...)
	}
	if merged.ExtendedErr == "" {
		merged.ExtendedErr = latest.ExtendedErr
	}
	merged.ExtendedErrors = append(merged.ExtendedErrors, latest.ExtendedErrors...)

	return &merged
}

func (r *Response) setReply(questions []dns.Question, msg *dns.Msg, rtt time.Duration, server string) {
	next := parseMessage(msg, rtt, server)
	next.Questions = r.Questions
	for _, q := range questions {
		next.Questions = append(next.Questions, Question{
			Name:  q.Name,
			Class: dns.ClassToString[q.Qclass],
			Type:  models.RecordTypeString(q.Qtype),
		})
	}
	next.Edns = mergeEdnsInfo(r.Edns, next.Edns)
	*r = next
}

// parseMessage takes a `dns.Message` and returns a custom
// Response data struct.
func parseMessage(msg *dns.Msg, rtt time.Duration, server string) Response {
	status := dns.RcodeToString[msg.Rcode]
	if status == "" {
		status = fmt.Sprintf("RCODE%d", msg.Rcode)
	}
	resp := Response{Status: status, Nameserver: server}
	timeTaken := fmt.Sprintf("%dms", rtt.Milliseconds())

	// Parse EDNS0 options if present
	resp.Edns = parseEdns(msg)
	if resp.Edns != nil {
		resp.Edns.Nameserver = server
	}

	// Parse Authorities section.
	for _, ns := range msg.Ns {
		// check for SOA record
		soa, ok := ns.(*dns.SOA)
		if !ok {
			// Currently we only check for SOA in Authority.
			// If it's not SOA, skip this message.
			continue
		}
		mname := soa.Ns + " " + soa.Mbox +
			" " + strconv.FormatInt(int64(soa.Serial), 10) +
			" " + strconv.FormatInt(int64(soa.Refresh), 10) +
			" " + strconv.FormatInt(int64(soa.Retry), 10) +
			" " + strconv.FormatInt(int64(soa.Expire), 10) +
			" " + strconv.FormatInt(int64(soa.Minttl), 10)
		h := ns.Header()
		name := toUnicodeDomain(h.Name)
		qclass := dns.Class(h.Class).String()
		ttl := strconv.FormatInt(int64(h.Ttl), 10) + "s"
		qtype := models.RecordTypeString(h.Rrtype)
		auth := Authority{
			Name:       name,
			Type:       qtype,
			TTL:        ttl,
			Class:      qclass,
			MName:      mname,
			Nameserver: server,
			RTT:        timeTaken,
			Status:     status,
		}
		resp.Authorities = append(resp.Authorities, auth)
	}
	// Parse Answers section.
	for _, a := range msg.Answer {
		var (
			h = a.Header()
			// Source https://github.com/jvns/dns-lookup/blob/main/dns.go#L121.
			parts = strings.Split(a.String(), "\t")
			ans   = Answer{
				Name:       toUnicodeDomain(h.Name),
				Type:       models.RecordTypeString(h.Rrtype),
				TTL:        strconv.FormatInt(int64(h.Ttl), 10) + "s",
				Class:      dns.Class(h.Class).String(),
				Address:    parts[len(parts)-1],
				RTT:        timeTaken,
				Nameserver: server,
				Status:     status,
			}
		)

		resp.Answers = append(resp.Answers, ans)
	}

	// Parse Additional section (glue records, extra A/AAAA for MX/SRV, etc.)
	for _, extra := range msg.Extra {
		h := extra.Header()

		// Skip OPT records (already displayed as EDNS information)
		if h.Rrtype == dns.TypeOPT {
			continue
		}

		parts := strings.Split(extra.String(), "\t")
		ans := Answer{
			Name:       toUnicodeDomain(h.Name),
			Type:       models.RecordTypeString(h.Rrtype),
			TTL:        strconv.FormatInt(int64(h.Ttl), 10) + "s",
			Class:      dns.Class(h.Class).String(),
			Address:    parts[len(parts)-1],
			RTT:        timeTaken,
			Nameserver: server,
			Status:     status,
		}
		resp.Additional = append(resp.Additional, ans)
	}

	return resp
}
