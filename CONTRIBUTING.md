# Contributing

Thanks for helping improve linkhub!

1. Fork the repo and create a branch: `git checkout -b feat/my-change`.
2. Run it locally: `go run ./cmd/linkhub` and open <http://localhost:8080>.
3. Keep packages small and focused: `store` (SQLite) and `web` (HTTP handlers, templates, assets).
4. Before opening a PR, run:
   ```bash
   gofmt -l . && go vet ./... && go test -race ./...
   docker run --rm -v "$PWD":/app -w /app golangci/golangci-lint:latest golangci-lint run
   ```
5. Use [Conventional Commits](https://www.conventionalcommits.org/) and add an entry under *Unreleased* in `CHANGELOG.md`.

The public page must keep working without JavaScript, and nothing may load from third-party hosts (the CSP forbids it).
