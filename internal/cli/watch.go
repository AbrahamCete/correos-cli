package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/AbrahamCete/correos-cli/internal/correos"
)

const (
	defaultWatchInterval = 5 * time.Minute
	defaultMinInterval   = 30 * time.Second
)

// WatchUpdate is one NDJSON line emitted by `correos watch` whenever parcel state changes.
type WatchUpdate struct {
	Event        string          `json:"event"` // "update" | "not_found"
	ObservedAt   string          `json:"observed_at"`
	TrackingCode string          `json:"tracking_code"`
	Parcel       *correos.Parcel `json:"parcel,omitempty"`
	ErrorCode    string          `json:"upstream_error_code,omitempty"`
	Message      string          `json:"message,omitempty"`
}

func (a *App) runWatch(args []string) int {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	interval := fs.Duration("interval", defaultWatchInterval, "poll interval (minimum 30s)")
	maxPolls := fs.Int("max-polls", 0, "maximum number of polls before stopping (0 = unlimited)")
	untilDelivered := fs.Bool("until-delivered", true, "exit 0 once the shipment reaches delivered")
	lang := fs.String("lang", "ES", "event text language (ES or EN)")
	human := fs.Bool("human", false, "human-readable output instead of NDJSON")
	timeout := fs.Duration("timeout", correos.DefaultTimeout, "HTTP timeout per poll")

	boolFlags := map[string]bool{"until-delivered": true, "human": true, "h": true, "help": true}
	if err := fs.Parse(reorderFlags(args, boolFlags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.printWatchHelp()
			return ExitOK
		}
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}

	minInterval := a.minWatchInterval
	if minInterval <= 0 {
		minInterval = defaultMinInterval
	}
	if *interval < minInterval {
		a.writeError(*human, ErrorDetail{
			Code:    "invalid_usage",
			Message: fmt.Sprintf("--interval must be at least %s to avoid hammering Correos", minInterval),
		})
		return ExitUsage
	}
	if *maxPolls < 0 {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: "--max-polls must be >= 0"})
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
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: "watch requires exactly one tracking code"})
		return ExitUsage
	}
	code, err := correos.SanitizeTrackingCode(fs.Arg(0))
	if err != nil {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	enc := json.NewEncoder(a.stdout)
	enc.SetEscapeHTML(false)

	lastFingerprint := ""
	polls := 0

	for {
		polls++
		pollCtx, cancel := context.WithTimeout(ctx, *timeout)
		parcel, err := a.client.Track(pollCtx, code, correos.TrackOptions{Lang: normLang})
		cancel()

		if err == nil {
			fp := parcelFingerprint(parcel)
			if fp != lastFingerprint {
				lastFingerprint = fp
				update := WatchUpdate{
					Event:        "update",
					ObservedAt:   time.Now().UTC().Format(time.RFC3339),
					TrackingCode: parcel.TrackingCode,
					Parcel:       parcel,
				}
				if *human {
					writeHumanStatus(a.stdout, summarizeParcel(parcel))
				} else if err := enc.Encode(update); err != nil {
					a.writeError(false, ErrorDetail{Code: "io_error", Message: err.Error()})
					return ExitError
				}
			}
			if *untilDelivered && parcel.Delivered {
				return ExitOK
			}
		} else {
			var nf *correos.NotFoundError
			var ue *correos.UpstreamError
			switch {
			case errors.As(err, &nf):
				fp := "not_found:" + nf.ErrorCode
				if fp != lastFingerprint {
					lastFingerprint = fp
					update := WatchUpdate{
						Event:        "not_found",
						ObservedAt:   time.Now().UTC().Format(time.RFC3339),
						TrackingCode: nf.TrackingCode,
						ErrorCode:    nf.ErrorCode,
						Message:      nf.Error(),
					}
					if *human {
						fmt.Fprintf(a.stdout, "%s  not_found — %s\n", nf.TrackingCode, nf.Description)
					} else if err := enc.Encode(update); err != nil {
						a.writeError(false, ErrorDetail{Code: "io_error", Message: err.Error()})
						return ExitError
					}
				}
			case errors.As(err, &ue) && ue.Blocked:
				return a.handleTrackError(*human, err)
			default:
				if ctx.Err() != nil {
					return ExitOK
				}
				return a.handleTrackError(*human, err)
			}
		}

		if *maxPolls > 0 && polls >= *maxPolls {
			return ExitOK
		}

		select {
		case <-ctx.Done():
			return ExitOK
		case <-time.After(*interval):
		}
	}
}

func parcelFingerprint(p *correos.Parcel) string {
	latestCode := ""
	latestTS := ""
	if p.LatestEvent != nil {
		latestCode = p.LatestEvent.Code
		latestTS = p.LatestEvent.Timestamp
	}
	return fmt.Sprintf("%s|%s|%s|%d", p.Status, latestCode, latestTS, len(p.Events))
}

func (a *App) printWatchHelp() {
	fmt.Fprint(a.stdout, `Usage: correos watch [flags] <code>

Poll a single Correos or Correos Express shipment politely and emit one NDJSON line
whenever its status or latest event changes. Stops automatically when delivered or
immediately if Correos returns HTTP 403/429.

Flags:
  --interval <duration>  Poll interval, minimum 30s (default: 5m)
  --max-polls <n>        Maximum polls before exiting (default: 0 = unlimited)
  --until-delivered      Exit 0 automatically once delivered (default: true)
  --lang <ES|EN>         Event text language (default: ES)
  --human                Human-readable output instead of NDJSON
  --timeout <duration>   HTTP timeout per poll (default: 15s)
`)
}
