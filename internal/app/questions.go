package app

import (
	"fmt"
	"os"
	"strings"

	"github.com/miekg/dns"
	"github.com/mr-karan/doggo/pkg/models"
	"golang.org/x/net/idna"
)

// LoadFallbacks sets fallbacks for options
// that are not specified by the user but necessary
// for the resolver.
func (app *App) LoadFallbacks() {
	if app.QueryFlags.QueryAny {
		app.QueryFlags.QTypes = models.GetCommonRecordTypes()
	} else if len(app.QueryFlags.QTypes) == 0 {
		if app.QueryFlags.UseIPv4 {
			app.QueryFlags.QTypes = append(app.QueryFlags.QTypes, "A")
		} else if app.QueryFlags.UseIPv6 {
			app.QueryFlags.QTypes = append(app.QueryFlags.QTypes, "AAAA")
		} else {
			app.QueryFlags.QTypes = append(app.QueryFlags.QTypes, "A")
			app.QueryFlags.QTypes = append(app.QueryFlags.QTypes, "AAAA")
		}
	}
	if len(app.QueryFlags.QClasses) == 0 {
		app.QueryFlags.QClasses = append(app.QueryFlags.QClasses, "IN")
	}
}

// PrepareQuestions takes a list of query names, query types and query classes
// and prepare a question for each combination of the above.
func (app *App) PrepareQuestions() error {
	queryTypes := make([]uint16, len(app.QueryFlags.QTypes))
	normalizedTypes := make([]string, len(app.QueryFlags.QTypes))
	for i, value := range app.QueryFlags.QTypes {
		queryType, err := models.ParseRecordType(value)
		if err != nil {
			return err
		}
		queryTypes[i] = queryType
		normalizedTypes[i] = models.RecordTypeString(queryType)
	}
	queryClasses := make([]uint16, len(app.QueryFlags.QClasses))
	for i, value := range app.QueryFlags.QClasses {
		queryClass, ok := dns.StringToClass[strings.ToUpper(value)]
		if !ok {
			return fmt.Errorf("invalid DNS class %q: use a known class name (such as IN, CH, or HS)", value)
		}
		queryClasses[i] = queryClass
	}
	app.QueryFlags.QTypes = normalizedTypes

	for _, n := range app.QueryFlags.QNames {
		// Convert IDN (internationalized domain names) to ASCII-compatible encoding (punycode)
		// This allows domains with unicode characters (umlauts, etc.) to be resolved properly
		asciiName, err := idna.ToASCII(n)
		if err != nil {
			return fmt.Errorf("converting domain name %q to ASCII: %w", n, err)
		}

		for _, queryType := range queryTypes {
			for _, queryClass := range queryClasses {
				app.Questions = append(app.Questions, dns.Question{
					Name:   asciiName,
					Qtype:  queryType,
					Qclass: queryClass,
				})
			}
		}
	}
	return nil
}

// ReverseLookup is used to perform a reverse DNS Lookup
// using an IPv4 or IPv6 address.
// Query Type is set to PTR, Query Class is set to IN.
// Query Names must be formatted in in-addr.arpa. or ip6.arpa format.
func (app *App) ReverseLookup() {
	app.QueryFlags.QTypes = []string{"PTR"}
	app.QueryFlags.QClasses = []string{"IN"}
	formattedNames := make([]string, 0, len(app.QueryFlags.QNames))

	for _, n := range app.QueryFlags.QNames {
		addr, err := dns.ReverseAddr(n)
		if err != nil {
			app.Logger.Error("error formatting address", "error", err)
			os.Exit(2)
		}
		formattedNames = append(formattedNames, addr)
	}
	app.QueryFlags.QNames = formattedNames
}
