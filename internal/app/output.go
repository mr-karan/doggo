package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fatih/color"
	"github.com/mr-karan/doggo/pkg/resolvers"
	"github.com/olekukonko/tablewriter"
	"github.com/olekukonko/tablewriter/tw"
)

const maxEDEExtraTextDisplayLength = 256

var (
	TerminalColorGreen   = color.New(color.FgGreen, color.Bold).SprintFunc()
	TerminalColorBlue    = color.New(color.FgBlue, color.Bold).SprintFunc()
	TerminalColorYellow  = color.New(color.FgYellow, color.Bold).SprintFunc()
	TerminalColorCyan    = color.New(color.FgCyan, color.Bold).SprintFunc()
	TerminalColorRed     = color.New(color.FgRed, color.Bold).SprintFunc()
	TerminalColorMagenta = color.New(color.FgMagenta, color.Bold).SprintFunc()
)

func (app *App) outputJSON(rsp []resolvers.Response) error {
	jsonOutput := struct {
		Responses []resolvers.Response `json:"responses"`
	}{
		Responses: rsp,
	}

	// Pretty print with 4 spaces.
	res, err := json.MarshalIndent(jsonOutput, "", "    ")
	if err != nil {
		return fmt.Errorf("unable to output data in JSON: %w", err)
	}
	_, err = fmt.Printf("%s\n", res)
	return err
}

func (app *App) outputShort(rsp []resolvers.Response) error {
	for _, r := range rsp {
		for _, a := range r.Answers {
			if _, err := fmt.Printf("%s\n", a.Address); err != nil {
				return err
			}
		}
		for _, a := range r.Additional {
			if _, err := fmt.Printf("%s\n", a.Address); err != nil {
				return err
			}
		}
	}
	return nil
}

func (app *App) outputTerminal(rsp []resolvers.Response) error {
	// Disables colorized output if user specified.
	if !app.QueryFlags.Color {
		color.NoColor = true
	}

	// Conditional Time column.
	// Tablewriter discards destination write errors, so write the rendered bytes ourselves.
	var output bytes.Buffer
	table := tablewriter.NewWriter(&output)
	table.Options(
		tablewriter.WithRendition(tw.Rendition{
			Borders: tw.Border{
				Left:   tw.Off,
				Right:  tw.Off,
				Top:    tw.Off,
				Bottom: tw.Off,
			},
			Settings: tw.Settings{
				Separators: tw.Separators{
					ShowHeader:     tw.Off,
					ShowFooter:     tw.Off,
					BetweenRows:    tw.Off,
					BetweenColumns: tw.Off,
				},
				Lines: tw.Lines{
					ShowTop:        tw.Off,
					ShowBottom:     tw.Off,
					ShowHeaderLine: tw.Off,
					ShowFooterLine: tw.Off,
				},
			},
			Symbols: tw.NewSymbols(tw.StyleLight),
		}),
		tablewriter.WithPadding(tw.Padding{Left: "", Right: "  ", Overwrite: true}),
		tablewriter.WithRowAutoWrap(tw.WrapNormal),
		tablewriter.WithRowMaxWidth(30),
		tablewriter.WithHeaderAlignment(tw.AlignLeft),
	)

	header := []interface{}{"Name", "Type", "Class", "TTL", "Address", "Nameserver"}
	if app.QueryFlags.DisplayTimeTaken {
		header = append(header, "Time Taken")
	}

	outputStatus := false
	for _, r := range rsp {
		if r.Status != "" && r.Status != "NOERROR" {
			outputStatus = true
			break
		}
	}
	if outputStatus {
		header = append(header, "Status")
	}

	// Formatting options for the table.
	table.Header(header...)

	for _, r := range rsp {
		if r.Status != "" && r.Status != "NOERROR" && len(r.Answers)+len(r.Authorities)+len(r.Additional) == 0 {
			var q resolvers.Question
			if len(r.Questions) > 0 {
				q = r.Questions[len(r.Questions)-1]
			}
			row := []string{TerminalColorGreen(q.Name), getColoredType(q.Type), q.Class, "", "", r.Nameserver}
			if app.QueryFlags.DisplayTimeTaken {
				row = append(row, "")
			}
			if err := table.Append(append(row, TerminalColorRed(r.Status))); err != nil {
				return fmt.Errorf("error adding response status row: %w", err)
			}
		}
		for _, ans := range r.Answers {
			typOut := getColoredType(ans.Type)
			output := []string{TerminalColorGreen(ans.Name), typOut, ans.Class, ans.TTL, ans.Address, ans.Nameserver}
			// Print how long it took
			if app.QueryFlags.DisplayTimeTaken {
				output = append(output, ans.RTT)
			}
			if outputStatus {
				output = append(output, TerminalColorRed(ans.Status))
			}
			if err := table.Append(output); err != nil {
				return fmt.Errorf("error adding answer row: %w", err)
			}
		}
		for _, auth := range r.Authorities {
			var typOut string
			switch typ := auth.Type; typ {
			case "SOA":
				typOut = TerminalColorRed(auth.Type)
			default:
				typOut = TerminalColorBlue(auth.Type)
			}
			output := []string{TerminalColorGreen(auth.Name), typOut, auth.Class, auth.TTL, auth.MName, auth.Nameserver}
			// Print how long it took
			if app.QueryFlags.DisplayTimeTaken {
				output = append(output, auth.RTT)
			}
			if outputStatus {
				output = append(output, TerminalColorRed(auth.Status))
			}
			if err := table.Append(output); err != nil {
				return fmt.Errorf("error adding authority row: %w", err)
			}
		}
		for _, additional := range r.Additional {
			typOut := getColoredType(additional.Type)
			output := []string{TerminalColorGreen(additional.Name), typOut, additional.Class, additional.TTL, additional.Address, additional.Nameserver}
			// Print how long it took
			if app.QueryFlags.DisplayTimeTaken {
				output = append(output, additional.RTT)
			}
			if outputStatus {
				output = append(output, TerminalColorRed(additional.Status))
			}
			if err := table.Append(output); err != nil {
				return fmt.Errorf("error adding additional row: %w", err)
			}
		}
	}
	if err := table.Render(); err != nil {
		return fmt.Errorf("error rendering table: %w", err)
	}
	if _, err := output.WriteTo(color.Output); err != nil {
		return fmt.Errorf("error writing table: %w", err)
	}

	groups := groupEdnsByNameserver(rsp)
	if len(groups) == 0 {
		return nil
	}

	var footer strings.Builder
	_, _ = fmt.Fprintln(&footer)
	_, _ = fmt.Fprintln(&footer, TerminalColorYellow("EDNS Information:"))
	for _, group := range groups {
		_, _ = fmt.Fprintf(&footer, "  Nameserver: %s\n", TerminalColorCyan(group.nameserver))
		metadata := group.metadata
		if metadata.NSID != "" {
			_, _ = fmt.Fprintf(&footer, "    NSID: %s\n", TerminalColorCyan(metadata.NSID))
		}
		if metadata.Cookie != "" {
			_, _ = fmt.Fprintf(&footer, "    Cookie: %s\n", TerminalColorCyan(metadata.Cookie))
		}
		if metadata.Subnet != "" {
			_, _ = fmt.Fprintf(&footer, "    Client Subnet: %s (Scope: %d)\n",
				TerminalColorCyan(metadata.Subnet), metadata.SubnetScope)
		}
		if metadata.UDPSize > 0 {
			_, _ = fmt.Fprintf(&footer, "    UDP Size: %s\n", TerminalColorCyan(fmt.Sprintf("%d", metadata.UDPSize)))
		}
		if metadata.DNSSECOk {
			_, _ = fmt.Fprintf(&footer, "    DNSSEC OK: %s\n", TerminalColorGreen("true"))
		}
		for _, extendedErr := range group.extendedErrors {
			_, _ = fmt.Fprintf(&footer, "    Extended Error: %s\n", TerminalColorRed(formatExtendedError(extendedErr)))
		}
	}
	_, err := io.WriteString(color.Output, footer.String())
	return err
}

type ednsOutputGroup struct {
	nameserver     string
	metadata       *resolvers.EdnsInfo
	extendedErrors []resolvers.ExtendedError
}

func groupEdnsByNameserver(responses []resolvers.Response) []ednsOutputGroup {
	groups := make([]ednsOutputGroup, 0)
	groupIndexes := make(map[string]int)

	for _, response := range responses {
		if response.Edns == nil {
			continue
		}
		nameserver := response.Edns.Nameserver
		if nameserver == "" {
			nameserver = "unknown"
		}

		groupIndex, exists := groupIndexes[nameserver]
		if !exists {
			groupIndex = len(groups)
			groupIndexes[nameserver] = groupIndex
			// Response order is deterministic, so the first response supplies
			// representative metadata without repeating it for every question.
			groups = append(groups, ednsOutputGroup{
				nameserver: nameserver,
				metadata:   response.Edns,
			})
		}
		groups[groupIndex].extendedErrors = append(
			groups[groupIndex].extendedErrors,
			response.Edns.ExtendedErrors...,
		)
	}

	return groups
}

func formatExtendedError(extendedErr resolvers.ExtendedError) string {
	result := fmt.Sprintf("%d", extendedErr.Code)
	if extendedErr.Description != "" {
		result += fmt.Sprintf(" (%s)", extendedErr.Description)
	}
	if extendedErr.ExtraText != "" {
		result += fmt.Sprintf(": %s", sanitizeEDEExtraText(extendedErr.ExtraText))
	}
	return result
}

func sanitizeEDEExtraText(text string) string {
	var (
		result          strings.Builder
		displayedLength int
	)

	for offset := 0; offset < len(text); {
		r, size := utf8.DecodeRuneInString(text[offset:])
		offset += size

		var token string
		switch r {
		case '\n':
			token = `\n`
		case '\r':
			token = `\r`
		case '\t':
			token = `\t`
		default:
			if r <= 0x1f || (r >= 0x7f && r <= 0x9f) {
				token = fmt.Sprintf(`\x%02x`, r)
			} else if unicode.Is(unicode.Cf, r) {
				if r <= 0xffff {
					token = fmt.Sprintf(`\u%04x`, r)
				} else {
					token = fmt.Sprintf(`\U%08x`, r)
				}
			} else {
				token = string(r)
			}
		}

		tokenLength := utf8.RuneCountInString(token)
		limit := maxEDEExtraTextDisplayLength
		if offset < len(text) {
			limit-- // Reserve one display character for the ellipsis.
		}
		if displayedLength+tokenLength > limit {
			result.WriteRune('…')
			return result.String()
		}

		result.WriteString(token)
		displayedLength += tokenLength
	}

	return result.String()
}
func getColoredType(t string) string {
	switch t {
	case "A":
		return TerminalColorBlue(t)
	case "AAAA":
		return TerminalColorBlue(t)
	case "MX":
		return TerminalColorMagenta(t)
	case "NS":
		return TerminalColorCyan(t)
	case "CNAME":
		return TerminalColorYellow(t)
	case "TXT":
		return TerminalColorYellow(t)
	case "SOA":
		return TerminalColorRed(t)
	default:
		return TerminalColorBlue(t)
	}
}

// Output takes a list of `dns.Answers` and based
// on the output format specified displays the information.
func (app *App) Output(responses []resolvers.Response) error {
	if app.QueryFlags.ShowJSON {
		return app.outputJSON(responses)
	} else if app.QueryFlags.ShortOutput {
		return app.outputShort(responses)
	}
	return app.outputTerminal(responses)
}
