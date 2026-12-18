# Development, Testing & Releases

## Project Layout

| Directory | Responsibility |
| --- | --- |
| `agent/` | Model interaction, tool loop, local routing, and task scheduling |
| `app/`, `cli/`, `tui/`, `web/` | Application core and terminal / Web / CLI interfaces |
| `tools/`, `codegraph/`, `ocr/` | Tools, code graph, and local PaddleOCR |
| `internal/lsp/` | LSP discovery, on-demand installation, version management, and process pool |
| `config/`, `session/` | Model configuration and session persistence |
| `mcp/`, `skill/`, `workflow/` | MCP, Skills, and JavaScript workflows |

## Build Tags

The default build includes both terminal and Web interfaces. You can omit either:

```bash
go build -tags no_tui .   # Omit terminal UI
go build -tags no_web .   # Omit Web panel
```

## Pre-Commit Verification

Run the following from the repository root. Short tests run offline using local mocks with no API key, IDE, or language servers required:

```bash
gofmt -l .
go mod verify
go vet ./...
go build ./...
go test -short -count=1 -timeout 5m ./...
```

On Linux (with CGO and a C compiler), you can also run race detection and coverage:

```bash
GORACE=atexit_sleep_ms=0 go test -race -short -count=1 -timeout 10m ./...
go test -short -coverprofile=coverage.out ./...
go tool cover -html=coverage.out
```

- Omit `-short` to run local model and real LSP integration tests (may download models).
- To run live API tests (consumes model credits), set `AXON_LIVE_GOAL=1` and run `go test -v ./app -run TestLiveGoal`.

## Continuous Integration

- [CI](https://github.com/Lzcwbcgs/AxonCode/actions/workflows/ci.yml) runs on pushes and PRs. Docs-only PRs run path filtering and summary checks only (embedded skill changes still trigger full checks).
- Native builds & tests run across Linux, Windows, and macOS (plus `no_tui` / `no_web` on Linux), alongside Linux race/coverage checks and 6-target CGO-disabled cross-compilation.

### Real LSP Runtime Matrix

Manually trigger [LSP runtime matrix](../.github/workflows/lsp.yml) in GitHub Actions to verify real diagnostics for Go, Java, and TypeScript across Linux amd64, Windows amd64, and macOS arm64 (plus Rust, C, C++, and C# on Linux amd64).

Reproduce a single language locally in Bash:

```bash
AXON_TEST_LSP_MATRIX=go go test -count=1 -v -run '^TestLSPMatrix$' ./internal/lsp
```

Supported values: `go`, `java`, `typescript`, `rust`, `c`, `cpp`, `csharp`.

## Releases

- **Preview builds**: Trigger [Actions → release](https://github.com/Lzcwbcgs/AxonCode/actions/workflows/release.yml) manually to download `axoncode-preview` without publishing a release.
- **Official releases** (example `v0.2.0`):

```bash
git push origin main
git tag -a v0.2.0 -m "AxonCode v0.2.0"
git push origin v0.2.0
```

Tag pushes run native CI checks across Linux, Windows, and macOS before GoReleaser publishes 6 archives and `checksums.txt`. Pre-release tags (e.g. `v0.2.0-rc.1`) can be installed explicitly via `--version` / `-Version`.
