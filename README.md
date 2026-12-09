# stygai-status

[![CI](https://github.com/awaleha/stygai-status/actions/workflows/ci.yml/badge.svg)](https://github.com/awaleha/stygai-status/actions/workflows/ci.yml)

Status API for my Homepage dashboard. One Go service that answers the questions I care about on my homelab box: containers up? hardware ok? when did the last ZFS scrub run? when did the backups last succeed? Failures reach my phone through Healthchecks → ntfy.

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
                 ├── zpool list / zpool status ──► pool stag (last/next scrub)
                 ├── gopsutil ───────────────────► cpu, ram, disks, load
                 ├── docker socket API ──────────► containers
                 ├── healthchecks API ─► backup set, ping counts, checks
                 ├── immich API (asset.statistics) ► photo count
                 └── Cloudflare Pages API ─────────► site builds (production)
```

## Endpoints

| Endpoint | What |
|---|---|
| `GET /healthz` | liveness |
| `GET /api/status` | schema v2 snapshot: footer and ticker |

## Quickstart

`HC_URL`/`HC_KEY` (Healthchecks read key), `HC_RW_KEY` (read-write key for ping history), and `IMMICH_URL`/`IMMICH_KEY` (Immich API key) are optional. Without the read key the backup set and checks items are omitted; `HC_RW_KEY` enables the lore `backups` count and `streak` from ping history, while archive and the footer still work without it. The Immich key needs only `asset.statistics`; inside the compose network the URL is `http://immich_server:2283`. `CF_API_TOKEN` (Cloudflare Pages:Read), `CF_ACCOUNT_ID`, and `CF_PAGES_PROJECT` (`personal-website`) add the lore `builds` count: one GET to the Pages deployments endpoint with `env=production&per_page=1`, reading `result_info.total_count`; omit any of the three and `builds` is left out. `notify` needs `NTFY_URL`, plus `NTFY_TOKEN` if the topic requires auth. See `.env.example`.

```sh
go run ./cmd/stygai-status            # API on :8082
go run ./cmd/notify --topic alerts "backup done"
```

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

networks:
  homepage_default:
    external: true
  traefik_proxy:
    external: true
```

It joins the homepage and `traefik_proxy` networks; the API publishes no host ports. `make build` and `make test` cover the rest.

## Screenshots

![Homepage dashboard with zfs, system, and backups widgets](screenshots/finished-homepage-widgets.png)

## Security notes

- Tailnet-only. The API publishes no host ports — it lives on the internal docker network; Homepage fetches it server-side.
- No auth on the API itself. Access control is the tailnet plus the internal network.
- Docker socket mounted read-only; Healthchecks, Immich, and Cloudflare use read-only API keys, and the Immich key carries only `asset.statistics`.
