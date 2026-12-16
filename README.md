# cache-cdn

Static file server with two storage tiers. Point it at a cold mount (your durable storage) and optionally a hot mount (your cache). It checks the hot mount first, falls back to cold, and copies files from cold to hot in the background so the next request is fast.

Both mounts are just directories. What backs them is your business - rclone, NFS, a local disk, an S3 bucket mounted via FUSE. cache-cdn doesn't care.

```
request → hot mount → cold mount → 404
               ↑            |
               └── copy ────┘
```

## Two modes

**CDN mode** - set both `COLD_DIR` and `HOT_DIR`. Serves from hot when available, falls back to cold, backfills hot asynchronously. Use this when cache-cdn is the thing users hit directly.

**Serve mode** - set only `COLD_DIR`. Straight file server, no caching logic. Use this as a fallback origin behind something else (like a bucket with lifecycle expiry that sometimes 404s).

The mode picks itself based on whether `HOT_DIR` exists. No flag to set.

## Single pair (default)

With just `COLD_DIR` (and optional `HOT_DIR`) the server serves one pair on one port:

| Variable | Default | What it does |
|---|---|---|
| `COLD_DIR` | `/cold` | Where the durable files live (required) |
| `HOT_DIR` | *unset* | Where the cache lives (optional, enables CDN mode) |
| `LISTEN_ADDR` | `:8080` | Address to bind (legacy) |
| `STRIP_PREFIX` | | Strip this prefix from request paths before looking up files |
| `BACKFILL_WORKERS` | `4` | How many concurrent cold-to-hot copies to run |
| `CACHE_MAX_AGE` | `86400` | Cache-Control max-age in seconds |

## Multiple pairs (optional)

Set indexed vars to serve more than one (cold, hot) pair. Pair 0 uses `LISTEN_ADDR` (default `:8080`); any extra pairs go up sequentially from there (`:8081`, `:8082`, ...). Set `PORT_<i>` to override one pair's port. The number of pairs is whatever you define - no fixed limit. A single pair is just pair 0, so the same `LISTEN_ADDR` is the only port.

| Variable | What it does |
|---|---|
| `LISTEN_ADDR` | Pair 0's port (default `:8080`); extra pairs start above it |
| `COLD_DIR_<i>` | Cold mount for pair `i` (required to define pair `i`) |
| `HOT_DIR_<i>` | Hot mount for pair `i` (omit for serve mode) |
| `STRIP_PREFIX_<i>` | Path prefix to strip for pair `i` |
| `PORT_<i>` | Override a pair's port |

`BACKFILL_WORKERS` and `CACHE_MAX_AGE` apply to all pairs. Example - data on `:8081`, thumbs on `:8082`:

```
LISTEN_ADDR=:8081
COLD_DIR_0=/cold-data HOT_DIR_0=/hot-data
COLD_DIR_1=/cold-thumbs HOT_DIR_1=/hot-thumbs
```

A pair with no `HOT_DIR_<i>` runs in serve mode. Each pair is independent: its own backfill workers, its own `X-Cache`, its own port.

## Docker compose

CDN mode with two rclone-backed volumes:

```yaml
services:
  cdn:
    image: ghcr.io/benjithatfoxguy/cache-cdn:latest
    ports:
      - "127.0.0.1:8080:8080"
    environment:
      - COLD_DIR=/cold
      - HOT_DIR=/hot
    volumes:
      - cold-storage:/cold:ro
      - hot-cache:/hot

volumes:
  cold-storage:
    driver: rclone
    driver_opts:
      remote: "myremote:path/to/files"
      vfs_cache_mode: "full"
      vfs_cache_max_size: "10G"
      allow_other: "true"
  hot-cache:
    driver: rclone
    driver_opts:
      remote: "s3remote:mybucket"
      vfs_cache_mode: "full"
      allow_other: "true"
```

Serve mode is the same thing without `HOT_DIR` and the hot-cache volume.

## Endpoints

`GET /<path>` serves a file. `HEAD /<path>` does the same without a body. `GET /health` returns `OK`. `OPTIONS` handles CORS preflight.

## Response headers

`X-Cache` is either `hot` or `cold` so you can tell where the bytes came from. `Cache-Control`, `Content-Type`, and CORS headers are set on every response.

## Build

```
go build -o cache-cdn .
```

Stdlib only, no external deps.
