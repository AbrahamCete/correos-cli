# correos-cli

JSON-first command-line tool and read-only stdio MCP server for public **Correos** and **Correos Express** shipment tracking in Spain.

- **Zero external dependencies**: written in pure Go standard library (`CGO_ENABLED=0` static binary, embedded `time/tzdata`).
- **Keyless & read-only**: uses Correos' public `localizador` traceability endpoint — no account, no cookies, no API key, and no local session storage.
- **Agent-ready**: JSON on `stdout`, structured JSON errors on `stderr`, stable exit codes, and a built-in `correos mcp` stdio server.

> **Unofficial client**: `correos-cli` is not affiliated with or endorsed by Sociedad Estatal Correos y Telégrafos, S.A. or Correos Express. It reads the public consumer traceability endpoint (`localizador.correos.es`), which is not documented as a stable public API and may change without notice.

## Installation

### Install with Go (Go 1.24+)

```sh
go install github.com/AbrahamCete/correos-cli/cmd/correos@latest
```

Or build from source:

```sh
git clone https://github.com/AbrahamCete/correos-cli.git
cd correos-cli
go build -o correos ./cmd/correos
```

## Usage

### Track one shipment (JSON by default)

```sh
correos track PQ4F7G0712345670128001A
```

Human-readable output:

```sh
correos track PQ4F7G0712345670128001A --human
```

Useful flags:

- `--lang ES|EN` — language for upstream event text (default `ES`)
- `--last` — request only the latest event from Correos (`indUltEvento=S`)
- `--raw` — include the raw upstream `RawEnvelope` under `"raw"`
- `--human` — print human-readable text instead of JSON
- `--file <path|->` — read tracking codes from a file or stdin (`-`), ignoring blank lines and `#` comments
- `--timeout <duration>` — per-request HTTP timeout (default `15s`)

### Track multiple shipments (batch)

```sh
correos track PQ0011223344ES 3230001234567890
correos track --file codes.txt
printf "PQ0011223344ES\n" | correos track --file -
```

Batch lookups space consecutive HTTP requests (`250ms`) and isolate per-item errors inside `{ "results": [...], "summary": { "total", "found", "not_found", "errors" } }`.

### Compact status summary

```sh
correos status PQ4F7G0712345670128001A
correos status PQ4F7G0712345670128001A --human
```

### Watch a shipment until delivered (NDJSON)

```sh
correos watch PQ4F7G0712345670128001A --interval 5m
correos watch PQ4F7G0712345670128001A --interval 10m --human
```

`correos watch` polls politely (enforced minimum `--interval 30s`), emits one JSON line only when status or latest event changes, exits `0` automatically when delivered (`--until-delivered=true`), and stops immediately if Correos responds with HTTP `403` or `429`.

## Stable Exit Codes

| Code | Meaning |
|---|---|
| `0` | Found (or batch completed with at least one found shipment and zero upstream errors) |
| `1` | Network, upstream HTTP, response contract, or runtime error |
| `2` | Invalid flags, missing required arguments, or invalid tracking code format |
| `3` | Correos reported no traceability (`error.codError != "0"`, e.g. unknown or not yet scanned) |

In JSON mode, failures write a structured error envelope to `stderr`:

```json
{
  "error": {
    "code": "not_found",
    "message": "no traceability for PQ0011223344ES (codError=3: Sin Trazabilidad en Minerva.)",
    "tracking_code": "PQ0011223344ES",
    "upstream_error_code": "3"
  }
}
```

## MCP Server (`correos mcp`)

`correos mcp` serves a strictly **read-only** Model Context Protocol server over `stdio` (newline-delimited JSON-RPC 2.0).

Example MCP client configuration (Claude Code, Codex, Cursor, OpenCode):

```json
{
  "mcpServers": {
    "correos": {
      "command": "correos",
      "args": ["mcp"]
    }
  }
}
```

### Exposed MCP tools

Both tools declare `readOnlyHint: true`, `destructiveHint: false`, `idempotentHint: true`, and `openWorldHint: true`:

| Tool | Description |
|---|---|
| `correos_track` | Track a single Correos or Correos Express shipment (`tracking_code`, optional `lang`, `last_only`, `include_raw`). Returns `{found: false, ...}` with `isError: false` when Correos reports no traceability. |
| `correos_track_batch` | Track 1 to 25 shipments in one call (`tracking_codes`, optional `lang`, `last_only`), returning `{results, summary}`. |

No tool writes, cancels, books, or modifies anything.

## Normalized Statuses & Honesty Policy

Confirmed Correos (`A*`, `P*`, `G*`, `H*`, `I*`, `L*`, `M*`, `O*`) and Correos Express (`X*`) event codes are mapped to:

- `registered`
- `in_transit`
- `out_for_delivery`
- `at_pickup_point`
- `delivered`
- `returning`
- `problem`
- `unknown`

Any unrecognised `codEvento` is **never guessed**: it is returned as `status: "unknown"` with `known_status: false`, while preserving `raw_status_code` and `raw_status` (`desTextoResumen`).

## Privacy, Limits, and Caveats

- **No account or credentials**: nothing is stored on disk and no background service is installed.
- **No telemetry**: `correos-cli` only talks to `https://localizador.correos.es` (`CORREOS_BASE_URL` is strictly limited to loopback `localhost`/`127.0.0.1`/`::1` for local mock testing).
- **Tracking codes and `--raw` privacy**: treat tracking numbers as personal data and do not expose them in public logs. Passing `--raw` (or MCP `include_raw: true`) returns the raw Correos envelope, which may include `nombre_cliente` when provided by upstream.
- **No delivery ETA**: Correos' public consumer trace does not include an estimated delivery window.
- **Rate limits & retries**: upstream rate limits are undocumented; avoid aggressive polling. Single lookups retry at most once on transient `5xx`/network failures and **stop immediately without retrying** on HTTP `403` or `429`. Batch lookups pause `250ms` between requests, `correos watch` enforces a `30s` minimum interval, and MCP batches are capped at `25` codes per call.
- **No anti-bot bypass**: `correos-cli` sends an honest `User-Agent` and never attempts to bypass CAPTCHAs or WAF challenges.
- **Live verification status**: live checks against `localizador.correos.es` confirm HTTP `200`, array JSON envelope, and `error.codError="3"` handling. Delivered/pickup/Correos Express success payloads are verified against anonymized fixtures derived from real captures documented by `ha-parcel-integrations/ha-correos` (MIT).

## Development & Tests

Run the deterministic offline test suite (zero network calls):

```sh
go test -race -count=1 ./...
go vet ./...
```

Run the opt-in live check against `localizador.correos.es`:

```sh
CORREOS_LIVE=1 go test -v ./internal/correos -run TestClientTrackLive
```

### Interactive testing without a real tracking code

Start the local anonymized fixture server in one terminal:

```sh
go run ./scripts/mock-correos
```

Then run the CLI or MCP server against `CORREOS_BASE_URL=http://127.0.0.1:8787`:

```sh
CORREOS_BASE_URL=http://127.0.0.1:8787 go run ./cmd/correos track PQDEMO0002ES --human
CORREOS_BASE_URL=http://127.0.0.1:8787 go run ./cmd/correos track PQDEMO0001ES 3230001234567890 PQUNKNOWN01
CORREOS_BASE_URL=http://127.0.0.1:8787 go run ./cmd/correos status 3230009876543210 --human
```

Available demo codes: `PQDEMO0001ES` (Correos delivered), `PQDEMO0002ES` (pickup office after failed attempt), `3230001234567890` (Correos Express out for delivery), `3230009876543210` (Correos Express PUDO), `PQDEMO0005ES` (unmapped event -> `unknown`), `PQERROR503ES` (HTTP 503), and any other code (`codError=3`, exit code `3`).

## Acknowledgements

Verified Correos and Correos Express `codEvento` mappings and unit semantics build on public documentation from [ha-parcel-integrations/ha-correos](https://github.com/ha-parcel-integrations/ha-correos) (MIT).

## License

MIT — see [LICENSE](LICENSE).
