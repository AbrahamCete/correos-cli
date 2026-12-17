package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/AbrahamCete/correos-cli/internal/correos"
)

// BuildInfo carries release metadata injected at build time.
type BuildInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
}

// MCPRunner executes the stdio MCP server when `correos mcp` is invoked.
type MCPRunner func(ctx context.Context, client *correos.Client, version string, stdin io.Reader, stdout, stderr io.Writer) error

// AppConfig configures the CLI application dependencies.
type AppConfig struct {
	Client           *correos.Client
	Stdin            io.Reader
	Stdout           io.Writer
	Stderr           io.Writer
	Version          BuildInfo
	MCPRunner        MCPRunner
	MinWatchInterval time.Duration
}

// App is the command-line entry point for correos-cli.
type App struct {
	client           *correos.Client
	configErr        error
	stdin            io.Reader
	stdout           io.Writer
	stderr           io.Writer
	version          BuildInfo
	mcpRunner        MCPRunner
	minWatchInterval time.Duration
}

// NewApp creates an App with safe defaults for any omitted streams or client.
func NewApp(cfg AppConfig) *App {
	client := cfg.Client
	var configErr error
	if client == nil {
		var opts []correos.ClientOption
		if base := strings.TrimSpace(os.Getenv("CORREOS_BASE_URL")); base != "" {
			if err := validateLoopbackBaseURL(base); err != nil {
				configErr = err
			} else {
				opts = append(opts, correos.WithBaseURL(base))
			}
		}
		client = correos.NewClient(opts...)
	}
	stdin := cfg.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	stdout := cfg.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := cfg.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	version := cfg.Version
	if version.Version == "" {
		version.Version = "dev"
	}
	return &App{
		client:           client,
		configErr:        configErr,
		stdin:            stdin,
		stdout:           stdout,
		stderr:           stderr,
		version:          version,
		mcpRunner:        cfg.MCPRunner,
		minWatchInterval: cfg.MinWatchInterval,
	}
}

// validateLoopbackBaseURL restricts CORREOS_BASE_URL to localhost/loopback hosts
// for local mock testing so tracking codes cannot be silently redirected to arbitrary hosts.
func validateLoopbackBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("CORREOS_BASE_URL must be a valid http(s) loopback URL (localhost, 127.0.0.1, or ::1)")
	}
	host := strings.ToLower(u.Hostname())
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return fmt.Errorf("CORREOS_BASE_URL only allows loopback hosts (localhost, 127.0.0.1, ::1), got %q", u.Hostname())
	}
	return nil
}

// Run dispatches subcommands and returns one of the stable Exit* codes.
func (a *App) Run(args []string) int {
	if len(args) == 0 {
		a.printRootHelp()
		return ExitOK
	}

	switch args[0] {
	case "help", "-h", "--help":
		a.printRootHelp()
		return ExitOK
	case "version", "-v", "--version":
		return a.runVersion(args[1:])
	case "track":
		if a.configErr != nil {
			a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: a.configErr.Error()})
			return ExitUsage
		}
		return a.runTrack(args[1:])
	case "status":
		if a.configErr != nil {
			a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: a.configErr.Error()})
			return ExitUsage
		}
		return a.runStatus(args[1:])
	case "watch":
		if a.configErr != nil {
			a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: a.configErr.Error()})
			return ExitUsage
		}
		return a.runWatch(args[1:])
	case "mcp":
		if a.configErr != nil {
			a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: a.configErr.Error()})
			return ExitUsage
		}
		return a.runMCP(args[1:])
	default:
		a.writeError(false, ErrorDetail{
			Code:    "invalid_usage",
			Message: fmt.Sprintf("unknown command %q (run `correos --help` for usage)", args[0]),
		})
		return ExitUsage
	}
}

func (a *App) runVersion(args []string) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	human := fs.Bool("human", false, "human-readable output")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"human": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(a.stdout, "Usage: correos version [--human]")
			return ExitOK
		}
		a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if *human {
		fmt.Fprintf(a.stdout, "correos %s (%s %s)\n", a.version.Version, a.version.Commit, a.version.Date)
		return ExitOK
	}
	if err := writeJSON(a.stdout, a.version); err != nil {
		a.writeError(false, ErrorDetail{Code: "io_error", Message: err.Error()})
		return ExitError
	}
	return ExitOK
}

func (a *App) runTrack(args []string) int {
	fs := flag.NewFlagSet("track", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	lang := fs.String("lang", "ES", "event text language (ES or EN)")
	lastOnly := fs.Bool("last", false, "request only the latest event from upstream")
	includeRaw := fs.Bool("raw", false, "include raw upstream envelope in JSON output")
	human := fs.Bool("human", false, "human-readable text output instead of JSON")
	filePath := fs.String("file", "", "read tracking codes from a file (one per line, '-' for stdin)")
	timeout := fs.Duration("timeout", correos.DefaultTimeout, "HTTP timeout per request")

	boolFlags := map[string]bool{"last": true, "raw": true, "human": true, "h": true, "help": true}
	if err := fs.Parse(reorderFlags(args, boolFlags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.printTrackHelp()
			return ExitOK
		}
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}

	if *timeout <= 0 {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: "--timeout must be greater than 0"})
		return ExitUsage
	}
	normLang, err := correos.NormalizeLang(*lang)
	if err != nil {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}

	codes := append([]string{}, fs.Args()...)
	fromFile := false
	if *filePath != "" {
		fromFile = true
		fileCodes, err := a.readCodesFromFile(*filePath)
		if err != nil {
			a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
			return ExitUsage
		}
		codes = append(codes, fileCodes...)
	}

	if len(codes) == 0 {
		a.writeError(*human, ErrorDetail{
			Code:    "invalid_usage",
			Message: "provide at least one tracking code or --file <path|->",
		})
		return ExitUsage
	}

	opts := correos.TrackOptions{
		Lang:       normLang,
		LastOnly:   *lastOnly,
		IncludeRaw: *includeRaw,
	}

	// Single tracking code (positional, not --file) returns one Parcel directly.
	if len(codes) == 1 && !fromFile {
		ctx, cancel := context.WithTimeout(context.Background(), *timeout)
		defer cancel()

		parcel, err := a.client.Track(ctx, codes[0], opts)
		if err != nil {
			return a.handleTrackError(*human, err)
		}
		if *human {
			writeHumanParcel(a.stdout, parcel)
			return ExitOK
		}
		if err := writeJSON(a.stdout, parcel); err != nil {
			a.writeError(false, ErrorDetail{Code: "io_error", Message: err.Error()})
			return ExitError
		}
		return ExitOK
	}

	// Batch tracking always returns BatchResult on stdout with isolated per-item errors.
	batchTimeout := time.Duration(len(codes)) * (*timeout + correos.DefaultBatchDelay)
	ctx, cancel := context.WithTimeout(context.Background(), batchTimeout)
	defer cancel()

	res := a.client.TrackBatch(ctx, codes, opts)
	if *human {
		writeHumanBatch(a.stdout, res)
	} else if err := writeJSON(a.stdout, res); err != nil {
		a.writeError(false, ErrorDetail{Code: "io_error", Message: err.Error()})
		return ExitError
	}

	if res.Summary.Errors > 0 {
		return ExitError
	}
	if res.Summary.Found == 0 && res.Summary.NotFound > 0 {
		return ExitNotFound
	}
	return ExitOK
}

func (a *App) runStatus(args []string) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	lang := fs.String("lang", "ES", "event text language (ES or EN)")
	human := fs.Bool("human", false, "human-readable text output instead of JSON")
	timeout := fs.Duration("timeout", correos.DefaultTimeout, "HTTP timeout")

	boolFlags := map[string]bool{"human": true, "h": true, "help": true}
	if err := fs.Parse(reorderFlags(args, boolFlags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.printStatusHelp()
			return ExitOK
		}
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}

	if *timeout <= 0 {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: "--timeout must be greater than 0"})
		return ExitUsage
	}
	normLang, err := correos.NormalizeLang(*lang)
	if err != nil {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if fs.NArg() != 1 {
		a.writeError(*human, ErrorDetail{
			Code:    "invalid_usage",
			Message: "status requires exactly one tracking code",
		})
		return ExitUsage
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	parcel, err := a.client.Track(ctx, fs.Arg(0), correos.TrackOptions{Lang: normLang})
	if err != nil {
		return a.handleTrackError(*human, err)
	}

	summary := summarizeParcel(parcel)
	if *human {
		writeHumanStatus(a.stdout, summary)
		return ExitOK
	}
	if err := writeJSON(a.stdout, summary); err != nil {
		a.writeError(false, ErrorDetail{Code: "io_error", Message: err.Error()})
		return ExitError
	}
	return ExitOK
}

func (a *App) runMCP(args []string) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(a.stdout, "Usage: correos mcp\n\nStarts a read-only Model Context Protocol (MCP) server over stdio.")
			return ExitOK
		}
		a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if a.mcpRunner == nil {
		a.writeError(false, ErrorDetail{Code: "not_configured", Message: "MCP server is not wired"})
		return ExitError
	}
	if err := a.mcpRunner(context.Background(), a.client, a.version.Version, a.stdin, a.stdout, a.stderr); err != nil {
		a.writeError(false, ErrorDetail{Code: "mcp_error", Message: err.Error()})
		return ExitError
	}
	return ExitOK
}

func (a *App) handleTrackError(human bool, err error) int {
	var nf *correos.NotFoundError
	var ve *correos.ValidationError
	var ue *correos.UpstreamError

	switch {
	case errors.As(err, &nf):
		a.writeError(human, ErrorDetail{
			Code:              "not_found",
			Message:           nf.Error(),
			TrackingCode:      nf.TrackingCode,
			UpstreamErrorCode: nf.ErrorCode,
		})
		return ExitNotFound
	case errors.As(err, &ve):
		a.writeError(human, ErrorDetail{
			Code:    "invalid_usage",
			Message: ve.Error(),
		})
		return ExitUsage
	case errors.As(err, &ue):
		a.writeError(human, ErrorDetail{
			Code:       "upstream_error",
			Message:    ue.Error(),
			HTTPStatus: ue.StatusCode,
		})
		return ExitError
	default:
		a.writeError(human, ErrorDetail{
			Code:    "error",
			Message: err.Error(),
		})
		return ExitError
	}
}

func (a *App) writeError(human bool, detail ErrorDetail) {
	if human {
		fmt.Fprintf(a.stderr, "error [%s]: %s\n", detail.Code, detail.Message)
		return
	}
	_ = writeJSON(a.stderr, ErrorEnvelope{Error: detail})
}

func (a *App) readCodesFromFile(path string) ([]string, error) {
	var r io.Reader
	if path == "-" {
		r = a.stdin
	} else {
		f, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("cannot open %q: %w", path, err)
		}
		defer f.Close()
		r = f
	}

	var codes []string
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		codes = append(codes, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("failed reading %q: %w", path, err)
	}
	return codes, nil
}

// reorderFlags moves flags ahead of positional arguments so users can write
// `correos track PQ123 --human` as naturally as `correos track --human PQ123`.
func reorderFlags(args []string, boolFlags map[string]bool) []string {
	var flags, positionals []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals = append(positionals, args[i:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			if !strings.Contains(arg, "=") {
				name := strings.TrimLeft(arg, "-")
				if !boolFlags[name] && i+1 < len(args) {
					i++
					flags = append(flags, args[i])
				}
			}
			continue
		}
		positionals = append(positionals, arg)
	}
	return append(flags, positionals...)
}

func (a *App) printRootHelp() {
	fmt.Fprint(a.stdout, `correos - JSON-first CLI and stdio MCP server for Correos and Correos Express tracking

Usage:
  correos <command> [flags] [arguments]

Commands:
  track <code...>   Track one or more Correos / Correos Express shipments (JSON by default)
  status <code>     Show compact status summary for a single shipment
  watch <code>      Stream NDJSON updates when a shipment changes until delivered
  mcp               Start the read-only MCP server over stdio
  version           Print version information
  help              Show this help message

Exit codes:
  0  Found (or batch completed with found parcels and no upstream errors)
  1  Network, upstream HTTP, or runtime error
  2  Invalid usage, flags, or tracking code format
  3  No traceability reported by Correos (codError == "3")

Run 'correos <command> --help' for command-specific flags.
`)
}

func (a *App) printTrackHelp() {
	fmt.Fprint(a.stdout, `Usage: correos track [flags] <code...>

Track one or more Correos or Correos Express parcels via the public keyless endpoint.

Flags:
  --lang <ES|EN>       Event text language (default: ES)
  --last               Request only the latest event from upstream
  --raw                Include the raw upstream JSON envelope
  --human              Human-readable text output instead of JSON
  --file <path|->      Read tracking codes from file (one per line, '#' comments ignored)
  --timeout <duration> HTTP timeout per request (default: 15s)
`)
}

func (a *App) printStatusHelp() {
	fmt.Fprint(a.stdout, `Usage: correos status [flags] <code>

Show a compact status summary for a single Correos or Correos Express parcel.

Flags:
  --lang <ES|EN>       Event text language (default: ES)
  --human              Human-readable text output instead of JSON
  --timeout <duration> HTTP timeout (default: 15s)
`)
}
