# Contributing

Issues and pull requests are welcome. For anything bigger than a fix, open an issue first.

```sh
go test ./...
golangci-lint run
CYCLOKEEPER_KEY=$(openssl rand -hex 32) go run ./cmd/cyclokeeper
```

- Add a test for each change in behaviour.
- Never edit a released database migration in `internal/store`. Append a new one.

## Commits and versions

Pull requests are squash merged, so give them a [Conventional Commits](https://www.conventionalcommits.org) title: `feat: ...`, `fix: ...`, `docs: ...`, and `feat!: ...` for a breaking change.

Versions follow [Semantic Versioning](https://semver.org). [release-please](https://github.com/googleapis/release-please) reads the commits and keeps a release pull request open. Merging it tags the version, updates the changelog and publishes the image. Before 1.0, breaking changes raise the minor version.
