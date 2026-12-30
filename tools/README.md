# Tools

This directory contains utility scripts and tools for manual execution. Each tool is built as a separate binary.

## Available Tools

Each tool can be run directly:

```bash
./bin/<tool-name> [arguments]
```

### Scheduled Tools

These tools are scheduled via the crontab in the sibling `infra` repository:

- `cheat-detection` - Runs cheat detection and account maintenance
- `leaderboard-clan-crawl` - Crawls clans for top leaderboard players
- `manifest-downloader` - Downloads the Destiny 2 manifest
- `process-missed-pgcrs` - Processes missed PGCRs
- `refresh-view` - Refreshes materialized views
- `collect-activity-modifiers` - Records Master raid surges from Bungie public milestones (meant to run hourly via cron)

### Other Tools

These tools are available to run manually and are not listed as scheduled jobs:

- `activity-history-scan` - Scans player activity history
- `check-clickhouse` - Compares Postgres runs with their ClickHouse copies and, with `-apply`, queues differences for Iris without waiting on outbox size
- `clear-flags` - Clears player flags
- `clear-player` - Clears a player's data
- `enqueue-cheat-check` - Queues instance IDs for cheat checks
- `find-taxis` - Finds taxi runs
- `fix-malformed-pgcrs` - Fixes malformed PGCR data
- `fix-sherpa-clears` - Rebuilds sherpa and first-clear data
- `flag-restricted-pgcrs` - Flags restricted PGCRs
- `log-raw-pgcr` - Logs a raw PGCR
- `process-single-pgcr` - Processes a single PGCR by instance ID
- `recount-team-size` - Recounts team sizes
- `replay-subscription-instance` - Replays an instance through the subscriptions pipeline
- `reset-cheat-levels` - Resets cheat levels
- `seed` - Seeds database data
- `subscription-onboard` - Onboards clan or player subscription rules

## Building

Build all tools:

```bash
make tools
```

This will build each tool as a separate binary in `./bin/<tool-name>`.

Or build a specific tool manually:

```bash
go build -o ./bin/<tool-name> ./tools/<tool-name>
```

## Running

Run a built tool directly:

```bash
./bin/<tool-name> [arguments]
```

## Structure

Each tool is in its own directory under `tools/`:
- `tools/<tool-name>/main.go` - The tool implementation

Each tool is a standalone binary with its own `main()` function.
