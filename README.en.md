<div align="center">

# AxonCode

**An AI coding assistant for understanding, planning, and changing code in your terminal.**

DeepSeek and OpenAI-compatible APIs · Built-in code graph and local OCR · Built with Go

[Quick start](#quick-start) · [Usage](#usage) · [Configuration](#configuration-and-extensions) · [Development](#development) · [简体中文](README.md) · [日本語](README.ja.md) · [한국어](README.ko.md)

[![Go](https://img.shields.io/badge/Go-1.25.8%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/) [![License](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE) ![Platforms](https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-lightgrey)

</div>

AxonCode runs in your project directory. Ask it to explain code, find callers, edit files, or carry out tasks; it reads the project and invokes tools as needed. In the default review mode, file writes and shell commands require your confirmation.

## Features

- **Code navigation:** Find definitions, references, calls, implementations, and affected code with the built-in code graph. Go uses `go/types`.
- **Model choice:** Use DeepSeek, Xiaomi MiMo, Kimi, Qwen, or a custom OpenAI-compatible API. Configure flash and pro independently and route tasks locally.
- **Task execution:** Track sequential work with Todo, run independent subtasks with Plan DAG, and save repeatable JavaScript Workflows.
- **Three interfaces:** Interactive terminal, browser-based Web panel, and `exec` for scripts and pipelines.
- **Persistent sessions:** Restore conversations and tool calls, switch sessions, and compress long contexts.
- **Extensions:** MCP, Skills, file references, and local OCR. OCR models are downloaded on first use.
- **Controls:** Read-only, automatic, and review modes, plus native and Docker sandbox options.

## Quick start

### Requirements

- Windows, macOS, or Linux; [Go 1.25.8 or later](https://go.dev/dl/) to build from source.
- A supported model service and API key. Local routing and OCR download models on first use.
- On Windows, if ONNX Runtime DLL initialization fails, check the matching [Microsoft Visual C++ runtime](https://learn.microsoft.com/cpp/windows/latest-supported-vc-redist).

### 1. Get and build

```bash
git clone https://github.com/Lzcwbcgs/AxonCode.git
cd AxonCode
```

Windows PowerShell:

```powershell
go build -o axoncode.exe .
```

macOS / Linux:

```bash
go build -o axoncode .
```

You can also download a package for your system and architecture from [GitHub Releases](https://github.com/Lzcwbcgs/AxonCode/releases).

### 2. Start in your project directory

The executable is created in the AxonCode source directory. Add it to `PATH`, then run it in the project you want to work on:

```bash
cd /path/to/your/project
axoncode
```

In Windows PowerShell, use a path such as `cd C:\path\to\your\project`. If the executable is not on `PATH`, launch it by its full path, for example `& "C:\path\to\AxonCode\axoncode.exe"`. The current directory is the workspace; replace the example paths with your own.

### 3. Configure a model and start

On first launch, select a provider and enter its API key. The wizard saves configuration to `~/.axoncode/model.yaml`; use `/config` to change it later. Enter a task, for example:

```text
Explain this project's structure and find where user input is handled.
```

Use `/help` for help and `/exit` to quit. Type `@` in the input box to select a project file or directory for the model to read as needed.

## Usage

### Choose an operation mode

| Mode | Command | Behavior |
| --- | --- | --- |
| Review | `/review` | Default; confirms file writes and shell commands |
| Auto | `/auto` | Executes tool calls automatically |
| Plan | `/plan` | Disables file writes and shell commands for read-only analysis |

Use `/sandbox` to select `native`, `docker`, or `off`. Native is the default and uses available OS isolation; platforms without a supported mechanism fall back to a software policy. Specify a Docker image with `/sandbox docker <image>`.

### Use the browser

First configure a model in the interactive interface, then run in your project directory:

```bash
axoncode web
```

Open the token-bearing address printed in the terminal; press `Ctrl+C` to stop. The default is a random local port; `/web-config` changes the bind address and port. The Web panel controls sessions and local tools and uses plain HTTP. Protect its URL and expose it only on trusted networks.

Plain `axoncode` starts the terminal and any enabled Web panel, sharing the task queue, approvals, and sessions. `axoncode web` runs standalone without the terminal interface.

### Use scripts

After configuring a model, run a one-off task:

```bash
axoncode exec "Explain the structure of this project"
cat error.log | axoncode exec "Analyze this error log"
```

`exec` prints the result to stdout for pipelines and scripts. **It uses automatic mode and does not ask for tool approval**; check the task and workspace first. It runs an independent one-off task and does not take over another process's session.

### Models and sessions

| Command | Purpose |
| --- | --- |
| `/config` | Configure provider and API key |
| `/provider` | Switch configured providers |
| `/model` | Select automatic routing, flash, or pro; `/model flash` also works |
| `/reasoning` | Set reasoning parameters for flash and pro separately |
| `/new` / `/sessions` | Start or switch conversations |
| `/compact` | Compress context manually |
| `/status` | Toggle the status bar; `Ctrl+B` also works |
| `/lang` | Switch the interface between Chinese and English |

### Orchestrate tasks

**Todo** tracks sequential steps; **Plan DAG** schedules independent sub-agents according to dependencies. Save repeatable flows as Workflows:

```text
/ultracode <description>   Generate and save a workflow
/workflows                 List workflows
/workflow <name>           Run a workflow after confirmation
```

Workflows use JavaScript and can be stored in `.axoncode/workflows/`. Use `/working-mode` to select the `karpathy`, `openspec`, or `superpowers` methodology.

## Configuration and extensions

### Models

The setup wizard supports DeepSeek, Xiaomi MiMo, Kimi, Qwen, and custom providers. In `~/.axoncode/model.yaml`, flash and pro can each specify `base_url`, `model`, `api_key`, `max_tokens`, and `context_window`, including different providers. Providers configured through `/config` are saved to `~/.axoncode/provider.yaml` for switching with `/provider`.

Automatic routing selects the starting model locally without another LLM call and falls back to flash when the routing model is unavailable. Use `/model` to select manually, or `/router-list-pro` and `/router-list-flash` to inspect examples and the corresponding `/router-add-*` and `/router-delete-*` commands to adjust them. Configuration is stored in `~/.axoncode/router.yaml`.

### MCP and Skills

Use `/mcp-add`, `/mcp-list`, and `/mcp-delete` to manage MCP servers. Place Skills in the workspace's `.axoncode/skills/`, or use the user directories `~/.agents/skills/`, `~/.claude/skills/`, and `~/.axoncode/skills/`. Use `/skills` to list discovered skills.

### Code graph and OCR

The code graph queries definitions, references, callers, callees, implementations, and impact. Besides Go, it supports TypeScript, JavaScript, Python, Java, Rust, C, C++, C#, and other languages. Indexing runs in the background and updates on demand after changes.

**Optional LSP support.** Put `gopls`, `typescript-language-server` (with TypeScript), `pyright-langserver`, `rust-analyzer`, `clangd`, `jdtls` (Java), `csharp-ls` (C#), `intelephense` (PHP), `vscode-html-language-server` or `vscode-css-language-server` (CSS, SCSS, Less) on your PATH. Use trusted projects only, since servers may invoke build tools. Docker mode disables host LSP.

Run `axoncode lsp doctor` in a workspace to list candidate project roots, servers, markers and source files. CodeGraph `op=projects` shows the startup snapshot. Add `path` to check a file again. Discovery is read-only and never launches servers, downloads tools or runs project scripts.

The startup scan checks at most 4,096 entries with a 75 ms time budget checked between batches. It follows the graph’s root and directory exclusions and skips exact sample directory names such as `examples` and `demo`, keeping `example-app` and `sample-service`. Candidates need both a marker and a matching source file. File queries independently select the nearest applicable ancestor within the workspace (for example, a nested `go.mod` before an outer `go.work`), falling back to the file’s directory for standalone files. C# file queries share a separate 4,096-entry budget across ancestor directories and retain markers found within that budget. Exceeding the budget without a match returns an error.

No editor or language server is required for the built-in graph. Run `axoncode lsp doctor` to check executable discovery without an API key or launching servers. To override PATH, set the variable printed for a server (e.g. `AXONCODE_LSP_CSHARP_LS`) to its absolute executable path. Java checks `AXONCODE_LSP_JDTLS`, then `JDTLS_HOME/bin/jdtls`, then PATH. Configure a compatible JDK via `JAVA_HOME`. For Java and C#, start with an explicit diagnostics request to allow time for indexing. HTML and stylesheet queries require a file path and, for navigation, a source position. HTML checks focus on embedded styles and scripts.

Run `axoncode lsp doctor --probe rust-analyzer` with a server name from doctor to test just that server in a temporary directory without scanning the project. Docker mode and `AXONCODE_LSP=off` disable probes. `available` confirms the LSP handshake and clean exit only. It does not verify project builds. The timeout is 20 seconds (60 for Java and C#). Exit codes are 0 for success, 1 for a failed or disabled probe, and 2 for invalid arguments or an unknown server.

In `CodeGraph`, name-only queries use the graph. For precise `def` or `refs`, supply `path` and `name` to resolve a unique definition, or specify `path`, `line` and either `name` or `column` at a use site. Lines and UTF-16 columns start at 1. Named queries indicate when they fall back to graph results. Use `diagnostics` with `path` to check one file.

Servers start on the first semantic query. Agent writes and edits then report up to eight errors or warnings when available within three seconds. Set `AXONCODE_LSP=on` to start checks on the first edit, or `AXONCODE_LSP=off` to disable LSP.

Each workspace runs up to 4 servers (`AXONCODE_LSP_MAX_SERVERS`) and stops them after 10 minutes of inactivity (`AXONCODE_LSP_IDLE_TIMEOUT`, e.g. `90s` or `5m`). Requests for the same server and project root run in order. At capacity, eviction favors the least recently used idle server without queued requests. If every idle server has queued requests, older requests for other projects still get a turn. If all are busy, requests wait. By default an explicit query restarts a reclaimed server. Startup failures, disconnects and forced shutdowns after a transport timeout trigger a five-second retry delay for that server and root. CodeGraph `op=projects` shows server states, queue lengths and retry times.

OCR uses PaddleOCR to extract text from images. It downloads models and dictionaries on first use and can then work offline; ONNX Runtime may also be downloaded on demand. OCR extracts text and does not provide full multimodal visual understanding.

## Data storage

Configuration, API keys, MCP configuration, conversations, and model caches are stored under `~/.axoncode/`. Sessions are saved per workspace, with full history for recovery and text logs for search; long conversations are compressed. Protect the keys in your configuration files.

To uninstall, remove the executable. To also remove configuration and history, back up anything you need and delete `~/.axoncode/`.

## Development

PRs run `go test -short ./...` offline without an IDE or language servers. Run the [LSP runtime matrix](.github/workflows/lsp.yml) manually for Go, Java and TypeScript on Linux amd64, Windows amd64 and macOS arm64. Linux amd64 also covers Rust, C, C++ and C#. Missing or skipped cases fail the run. Cross-builds are reported separately.

```bash
go test ./...
```

The default build includes terminal and Web entry points. Use `go build -tags no_tui .` to omit the terminal or `go build -tags no_web .` to omit Web.

| Directory | Responsibility |
| --- | --- |
| `agent/` | Model interaction, tool loop, routing, and task scheduling |
| `app/`, `cli/`, `tui/`, `web/` | Application core and interfaces |
| `tools/`, `codegraph/`, `ocr/` | Tools, code graph, and local OCR |
| `config/`, `session/` | Model configuration and session persistence |
| `mcp/`, `skill/`, `workflow/` | MCP, Skills, and workflows |

Please report bugs and suggestions in [Issues](https://github.com/Lzcwbcgs/AxonCode/issues); pull requests are welcome. Include your OS, version, reproduction steps, and errors where possible, and remove API keys and other secrets.

## Acknowledgments and license

AxonCode is derived from itmisx's [deepx-code](https://github.com/itmisx/deepx-code), with Windows adaptations and a redesigned terminal interface. The original copyright notice is retained in [LICENSE](LICENSE).

Licensed under the [MIT License](LICENSE).
