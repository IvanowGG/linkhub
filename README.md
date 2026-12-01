<div align="center">

<img src="internal/web/static/favicon.svg" width="80" alt="linkhub logo" />

# linkhub

**A self-hosted "link in bio" page in a single Go binary: six themes, click counters and an HTMX admin with drag-and-drop ordering and a live preview.**

[![CI](https://github.com/IvanowGG/linkhub/actions/workflows/ci.yml/badge.svg)](https://github.com/IvanowGG/linkhub/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/IvanowGG/linkhub?sort=semver)](https://github.com/IvanowGG/linkhub/releases)
[![Docker](https://img.shields.io/badge/ghcr.io-ivanowgg%2Flinkhub-2496ed?logo=docker&logoColor=white)](https://github.com/IvanowGG/linkhub/pkgs/container/linkhub)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)
![Go](https://img.shields.io/badge/Go-1.27-00add8?logo=go&logoColor=white)
![HTMX](https://img.shields.io/badge/HTMX-2-3366cc)
![SQLite](https://img.shields.io/badge/SQLite-pure%20Go-003b57?logo=sqlite&logoColor=white)

<img src="docs/screenshots/admin-light.png" alt="The linkhub admin with links, click sparklines and a live phone preview" width="900" />

</div>

## Features

- **Your page**: avatar (an emoji or your initials), name, bio and big, tappable link buttons with emoji icons. Fast, no JavaScript, no trackers.
- **Six themes**: Aurora, Paper, Sunset, Forest, Ocean and Mono, switched with one click.
- **Click counters**: links go through `/go/{id}`, which counts the click and redirects. Browser prefetches and link-preview bots (Slack, Discord, Facebook…) are not counted.
- **HTMX admin**: edit the profile and theme, add, edit, hide and delete links inline, reorder by **drag and drop** or with the ↑/↓ buttons (keyboard friendly), and see a **14-day sparkline** and total per link.
- **Live preview**: a phone frame next to the editor reloads whenever you save.
- **First-run setup**: the first visit creates the admin account and your profile.
- **Secure defaults**: bcrypt passwords, HttpOnly SameSite sessions, CSRF tokens on every change (also for HTMX requests), Origin checks, login rate limiting, a strict CSP.
- **Single binary**: pure-Go SQLite, embedded templates and assets; ~27 MB distroless Docker image with a built-in healthcheck.

## Quick start

```bash
curl -O https://raw.githubusercontent.com/IvanowGG/linkhub/main/compose.yaml
curl -o .env https://raw.githubusercontent.com/IvanowGG/linkhub/main/.env.example
docker compose up -d     # open http://localhost:8080 and create your page
```

## Installation

| Way | How |
| --- | --- |
| **Docker Compose** | The three commands above. Data lives in the `linkhub-data` volume. |
| **Docker** | `docker run -d -p 8080:8080 -v linkhub:/data ghcr.io/ivanowgg/linkhub:latest` |
| **Binary** | Download the archive for your OS from [Releases](https://github.com/IvanowGG/linkhub/releases), unpack and run `./linkhub`. |
| **From source** | `go install github.com/IvanowGG/linkhub/cmd/linkhub@latest` (Go 1.27+). |

Put it behind any reverse proxy (Caddy, nginx, Traefik) and set `LINKHUB_PUBLIC_URL=https://links.example.com` to enable secure cookies.

## Usage

1. Open the site; the first visit asks for your display name, a username and a password.
2. In **Admin**, set an avatar emoji, a bio and a theme, then **Save profile**.
3. Add links (an emoji, a title and a URL; `example.com` becomes `https://example.com`, `mailto:` works too).
4. Drag rows by the ⋮⋮ handle or use ↑/↓ to reorder; **Hide** keeps a link without showing it.
5. Share your page; the sparklines fill up as people click.

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `LINKHUB_ADDR` | `:8080` | Listen address |
| `LINKHUB_DB` | `linkhub.db` (`/data/linkhub.db` in Docker) | SQLite database file |
| `LINKHUB_PUBLIC_URL` | – | Public URL; `https://` turns on secure cookies |
| `LINKHUB_SECURE_COOKIE` | `false` | Force the `Secure` cookie flag |
| `LINKHUB_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `LINKHUB_PORT` | `8080` | Host port in `compose.yaml` |

## Screenshots

| | |
| --- | --- |
| ![Aurora theme](docs/screenshots/public-aurora.png) | ![Paper theme](docs/screenshots/public-paper.png) |
| Aurora | Paper |
| ![Sunset theme](docs/screenshots/public-sunset.png) | ![Ocean theme](docs/screenshots/public-ocean.png) |
| Sunset | Ocean |
| ![Admin in dark mode](docs/screenshots/admin-dark.png) | <img src="docs/screenshots/mobile-forest.png" alt="Forest theme on a phone" width="260" /> |
| Admin in dark mode | Forest theme on a phone |

<details>
<summary>First-run setup</summary>

![Setup page](docs/screenshots/setup.png)

</details>

## Architecture

```
cmd/linkhub/            # main: env config, graceful shutdown, `healthcheck` subcommand
internal/
├── store/              # SQLite: profile, links (ordered), clicks, users, sessions
└── web/                # router, auth/CSRF middleware, handlers, HTMX partials, sparklines
    ├── templates/      # public page, admin page and partials (profile form, links panel, rows)
    └── static/         # public + admin CSS, htmx (vendored), drag-and-drop script
```

The admin is server-rendered: every HTMX action returns the updated fragment (a row or the whole links panel) and fires an `HX-Trigger` event that reloads the live preview.

## Development & tests

```bash
go run ./cmd/linkhub
go test -race ./...
docker run --rm -v "$PWD":/app -w /app golangci/golangci-lint:latest golangci-lint run
```

Tests cover the store (ordering, moves, validation, clicks per day, cascades) and the full HTTP flow through `httptest`: setup, CSRF, HTMX create/edit/toggle/move/drag-order/delete, profile updates, the click redirect (with bot and prefetch filtering), logout and login rate limiting.

## Roadmap

- Avatar image upload
- Social icon row (GitHub, Mastodon, LinkedIn…)
- Scheduled links (show between two dates)

## License

[MIT](LICENSE) © Ivailo Ivanov. Bundles [htmx](https://htmx.org) (BSD 2-Clause).
