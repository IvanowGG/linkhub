# Changelog

All notable changes to this project are documented here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [1.0.0] - 2026-12-01

### Added
- Public link page with avatar (emoji or initials), name, bio and link buttons with emoji icons.
- Six themes: Aurora, Paper, Sunset, Forest, Ocean and Mono.
- Click counting through `/go/{id}` redirects (prefetches and link-preview bots are ignored).
- HTMX admin: profile and theme editor, add/edit/hide/delete links, drag-and-drop and arrow-button reordering, 14-day click sparklines, live phone preview.
- First-run admin setup, login with rate limiting, CSRF protection, Origin checks, strict CSP.
- Pure-Go SQLite storage, `/healthz`, Docker image (distroless, non-root, healthcheck), compose file, release binaries and GHCR image.
