# stygai-status

[![CI](https://github.com/awaleha/stygai-status/actions/workflows/ci.yml/badge.svg)](https://github.com/awaleha/stygai-status/actions/workflows/ci.yml)

Status snapshot service for my homelab box (`stygai`), built for the personal site's status strip and my Homepage dashboard. One Go service collects host, pool, container, backup, certificate, photo, and site-build facts in one pass and renders them as four ticker stories: machine, hoard, care, and lore. Failures reach my phone through Healthchecks → ntfy.

Written as a Go learning project — stdlib-first, gopsutil the one heavyweight dependency.

stygai   == my home server

oldtown  == my home pc

## Architecture

```text
                        Tailscale (tailnet)
    oldtown (restic wrapper) ────────────┐
    phone (ntfy app) ────────────────────┤
                                         ▼
               traefik                    (tailnet only)
                    │           │
               /hc  │           │  /ntfy
                    ▼           ▼
             healthchecks ──alert──► ntfy ◄── notify CLI (from scripts)
                    ▲
      ping /start /exit (curl) from cron scripts
                    │
      homepage ◄──customapi── stygai-status (internal network only)
                 ├── zpool list / zpool status ──► pool stag (health, free, last scrub)
                 ├── gopsutil + /proc + /sys ────► cpu, load, uptime, temp, PSI, mem, ARC
                 ├── docker socket API ──────────► containers
                 ├── healthchecks API ───────────► checks, backup set, ping history
                 ├── immich API (asset.statistics) ► photo count
                 ├── Cloudflare Pages API ────────► site builds (production)
                 └── TLS handshake ───────────────► g cert, o cert expiry
```

## Endpoints

| Endpoint | What |
|---|---|
| `GET /healthz` | liveness |
| `GET /api/status` | schema 2 snapshot: envelope + ticker stories; the last successfully published snapshot when `-publish` is on |
| `GET /api/homepage` | flat ticker view for Homepage: `story_item` keys, `generated_at`, `age` |
| `GET /api/v2/publisher` | publisher loop status: enabled, last attempt/success/error, seq |

The snapshot is `schema`, `seq`, `generated_at`, `version`, and the `ticker` array. Four stories, up to five items each: `machine` (temp, pressure, load, ram, cpu), `hoard` (pool, free, arc, photos, containers), `care` (archive, scrub, g cert, o cert, checks), `lore` (up, epoch, backups, streak, builds).

## Cloudflare KV and Worker

With `-publish`, the publisher writes the snapshot to Cloudflare KV namespace `stygai-status`, key `status` (outbound HTTPS only; no inbound route to stygai). A Worker in the site repo (`worker/status-live/` in `crt-homepage`) serves that KV value at `https://awalehassan.com/api/status-live` with `cache-control: public, max-age=30`. The site bakes `/api/status` from the Worker at build time and falls back to `public/status.json`; Homepage reads the internal flat view at `/api/homepage`. The Worker needs only KV read; the publisher uses its own `CF_KV_API_TOKEN` (Workers KV Storage:Edit), separate from the Pages `CF_API_TOKEN`.

## Quickstart

`HC_URL` and `HC_RW_KEY` (Healthchecks read-write key) add the checks, backup set, and lore `backups`/`streak` items. `IMMICH_URL`/`IMMICH_KEY` adds the hoard `photos` count; the key needs only `asset.statistics`, and inside the compose network the URL is `http://immich_server:2283`. `CF_API_TOKEN` (Cloudflare Pages:Read), `CF_ACCOUNT_ID`, and `CF_PAGES_PROJECT` (`personal-website`) add the lore `builds` count: one GET to the Pages deployments endpoint with `env=production&per_page=1`, reading `result_info.total_count`. `CERT_G_ADDR`/`CERT_G_NAME` and `CERT_O_ADDR`/`CERT_O_NAME` add the care `g_cert` and `o_cert` expiry days for the grey-cloud wildcard and orange-cloud edge certs. `CF_KV_NAMESPACE_ID` and `CF_KV_API_TOKEN` (Workers KV Storage:Edit) are required with `-publish`/`-publish-once`; `CF_ACCOUNT_ID` is shared with Pages. Omit a source's env and its items are left out. `notify` needs `NTFY_URL`, plus `NTFY_TOKEN` if the topic requires auth. See `.env.example`.

```sh
go run ./cmd/stygai-status            # API on :9798
go run ./cmd/notify --topic alerts "backup done"
```

## Flags

| Flag | What |
|---|---|
| `-port` | listen port (default 9798, or `STYGAI_STATUS_PORT`) |
| `-publish` | publish snapshots to Cloudflare KV |
| `-publish-every` | publish cadence (default 120s) |
| `-publish-once` | publish one snapshot and exit |
| `-version` | print version and commit |
| `healthcheck` | positional: GET `/healthz` on loopback and exit |

Docker compose:

```yaml
services:
  stygai-status:
    build: .
    env_file: .env
    environment:
      - HOST_PROC=/host/proc
      - HOST_SYS=/host/sys
      - HOST_MACHINE_ID=/host/machine-id
      - STYGAI_STATUS_PORT=9798
    volumes:
      - /proc:/host/proc:ro
      - /sys:/host/sys:ro
      - /mnt/stag:/mnt/stag:ro
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - /run/dbus/system_bus_socket:/run/dbus/system_bus_socket:ro
      - /etc/machine-id:/host/machine-id:ro
    devices:
      - /dev/zfs:/dev/zfs
    group_add:
      - "994"                          # docker socket group on the host
    networks:
      - homepage_default
      - traefik_proxy
    healthcheck:
      test: ["CMD", "/usr/local/bin/stygai-status", "healthcheck"]
      interval: 30s
      timeout: 5s
      retries: 3
      start_period: 10s

networks:
  homepage_default:
    external: true
  traefik_proxy:
    external: true
```

It joins the homepage and `traefik_proxy` networks; the API publishes no host ports. `make build` and `make test` cover the rest.

## Security notes

- Tailnet-only. The API publishes no host ports — it lives on the internal docker network; Homepage fetches it server-side.
- No auth on the API itself. Access control is the tailnet plus the internal network.
- Docker socket mounted read-only; Healthchecks, Immich, and Cloudflare Pages use read-only API keys, and the Immich key carries only `asset.statistics`. The KV publisher uses a separate Workers KV Storage:Edit token.
