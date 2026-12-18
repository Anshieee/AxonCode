# Code Graph & LSP Semantic Queries

AxonCode ships with a built-in multi-language code graph that works out of the box without any IDE or language server. When you need type-level semantic navigation and live compiler diagnostics, AxonCode can discover, launch, and optionally manage LSP servers across 10 languages.

> [!NOTE]
> Language servers may invoke project build tools. Enable LSP only in trusted workspaces. Docker sandbox mode disables host LSP.

## Supported Language Servers

| Language | Server Command | Notes |
| --- | --- | --- |
| Go | `gopls` | Go 1.25+ |
| TypeScript / JavaScript | `typescript-language-server` | Requires TypeScript |
| Python | `pyright-langserver` | Node.js 20+ / npm 9+ |
| Rust | `rust-analyzer` | Rust / Cargo |
| C / C++ | `clangd` | — |
| Java | `jdtls` (Eclipse JDT LS) | Requires compatible JDK (`JAVA_HOME`) |
| C# | `csharp-ls` | Requires compatible .NET SDK |
| PHP / PHTML | `intelephense` | Interactive license confirmation required |
| HTML / HTM | `vscode-html-language-server` | From `vscode-langservers-extracted` |
| CSS / SCSS / Less | `vscode-css-language-server` | From `vscode-langservers-extracted` |

## Discovery & Diagnostics (`lsp doctor`)

Run `axoncode lsp doctor` inside any workspace to inspect candidate project roots, servers, markers, source files, and executable discovery paths:

```bash
axoncode lsp doctor
```

- Read-only and offline: requires no API key, launches no servers, downloads nothing, and runs no project scripts.
- Lookup order defaults to `PATH`, then AxonCode-managed active versions.
- Override any executable path with `AXONCODE_LSP_<COMMAND>` (uppercase, hyphens replaced by underscores), e.g. `AXONCODE_LSP_CSHARP_LS` or `AXONCODE_LSP_JDTLS`. Invalid explicit paths return an error.
- Java lookup order: `AXONCODE_LSP_JDTLS` → `JDTLS_HOME/bin/jdtls` → `PATH` → managed version. Each Java server uses an isolated temporary index.
- Startup scanning checks at most 4,096 directory entries with a 75 ms budget checked between batches, following graph exclusion rules and skipping exact sample directory names (`examples`, `demo`, while keeping `example-app`, `sample-service`). File queries walk upward to the nearest applicable marker (e.g. nested `go.mod` before outer `go.work`). C# file queries share a separate 4,096-entry ancestor budget.

### Probe a Single Server

```bash
axoncode lsp doctor --probe rust-analyzer
```

- Starts the server in an isolated temporary directory without scanning the workspace. Disabled in Docker mode or when `AXONCODE_LSP=off`.
- `available` verifies LSP handshake and clean exit only (not project build health). Timeout is 20s (60s for Java and C#).
- Exit codes: `0` success, `1` probe failed or disabled, `2` invalid arguments or unknown server.

## On-Demand Installation & Version Management

During an interactive session, the first semantic query (`def`, `refs`, or `diagnostics`) on a file attempts to start an existing server. If none is found, AxonCode prompts with the pinned version, source, runtime requirements, and target directory (defaulting to skip). After installation, AxonCode verifies an LSP handshake in an empty project before activating and retrying the query.

> Opening a project, post-edit diagnostics, `lsp doctor`, and `--probe` never trigger installation.

### Installation Matrix

| OS | Arch | [gopls v0.21.1](https://pkg.go.dev/golang.org/x/tools/gopls@v0.21.1) | [Eclipse JDT LS 1.54.0](https://download.eclipse.org/jdtls/milestones/1.54.0/) |
| --- | --- | --- | --- |
| Windows | amd64 | On-demand | On-demand |
| Windows | arm64 | On-demand | Manual |
| Linux | amd64 | On-demand | On-demand |
| Linux | arm64 | On-demand | On-demand |
| macOS | amd64 | On-demand | On-demand |
| macOS | arm64 | On-demand | On-demand |

Experimental on-demand support (pinned versions with integrity checks):

| Language | Pinned Version | Runtime & Source | Platforms |
| --- | --- | --- | --- |
| Python | pyright 1.1.405 | Node.js 20+, npm 9+ | All 6 targets |
| TypeScript / JavaScript | typescript-language-server 4.3.4, typescript 5.8.3 | Node.js 20+, npm 9+ | All 6 targets |
| HTML / CSS / SCSS / Less | vscode-langservers-extracted 4.10.0 | Node.js 20+, npm 9+ | All 6 targets |
| Rust | rust-analyzer 2025-12-15 | Rust, Cargo, GitHub Releases | All 6 targets (GNU on Linux) |
| C / C++ | clangd 21.1.8 | GitHub Releases | Win/Linux amd64, macOS amd64/arm64 |
| C# | csharp-ls 0.16.0 | .NET SDK 8+, NuGet | All 6 targets |
| PHP / PHTML | intelephense 1.14.4 | Node.js 20+, npm 9+ | All 6 targets (interactive license prompt) |

**Security & Configuration**:

- `AXONCODE_LSP_INSTALL=ask` (default). Set `allow` only in trusted projects/sources, or `off` to disable installation.
- Managed servers live in `~/.axoncode/lsp/<server>/<os>-<arch>/` with `manifest.json` tracking versions and checksums, serialized via file locks without touching system `PATH`.
- npm installs use isolated lockfiles, official registry, SHA-512 integrity, and `npm ci --ignore-scripts`.
- Rust and C/C++ default to manual instructions unless you provide verified checksums via `AXONCODE_LSP_RUST_ANALYZER_SHA256` or `AXONCODE_LSP_CLANGD_SHA256` (`version/archive=64-hex-sha256`).

### Managing Versions (`/lsp`)

Type `/lsp` in the TUI or run `axoncode lsp` directly (no model configuration needed) to inspect, pin/unpin, upgrade, roll back, uninstall, or clean up managed server versions. Upgrades and rollbacks verify handshakes in a temporary empty project before switching.

## Agent Queries & Post-Edit Diagnostics

Agents use the unified `CodeGraph` tool:

```json
{"op":"refs","name":"Manager.Close","path":"internal/lsp/manager.go"}
{"op":"def","path":"main.go","line":42,"name":"Open"}
{"op":"diagnostics","path":"main.go"}
```

- Lines and UTF-16 columns are 1-based. When LSP is unavailable, named `def` / `refs` queries fall back to the built-in code graph and note the fallback.
- Once a server is active, Agent `Write` / `Update` calls attach up to 8 diagnostics (errors/warnings) available within a 3-second budget. Set `AXONCODE_LSP=on` to start checks on the first edit, or `AXONCODE_LSP=off` to disable LSP.
- For Java and C#, start with an explicit `diagnostics` request to allow indexing time.

## Concurrency & Idle Reaping

- Each workspace runs up to 4 concurrent servers (`AXONCODE_LSP_MAX_SERVERS`) and reaps idle servers after 10 minutes (`AXONCODE_LSP_IDLE_TIMEOUT`, e.g. `90s`, `5m`).
- At capacity, eviction favors the least recently used idle server with no queued requests. Requests for the same server and project root run sequentially.
- Startup failures, disconnects, or transport timeouts trigger a 5-second retry cooldown. Inspect live server states via `CodeGraph` `op=projects`.
