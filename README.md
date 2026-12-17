<div align="center">

# AxonCode

**在终端里理解代码、规划任务并完成修改的 AI 编程助手。**

支持 DeepSeek 和 OpenAI 兼容接口 · 内置代码图谱与本地 OCR · Go 构建

[快速开始](#快速开始) · [使用指南](#使用指南) · [配置与扩展](#配置与扩展) · [开发](#开发) · [English](README.en.md) · [日本語](README.ja.md) · [한국어](README.ko.md)

[![CI](https://github.com/Lzcwbcgs/AxonCode/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Lzcwbcgs/AxonCode/actions/workflows/ci.yml) [![Go](https://img.shields.io/badge/Go-1.25.8%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/) [![License](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE) ![Platforms](https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-lightgrey)

</div>

AxonCode 在你的项目目录中运行。你可以用自然语言让它解释代码、查找调用关系、修改文件或执行任务；它会按需读取项目、调用工具并报告结果。默认审核模式下，文件修改和 Shell 操作需要你的确认。

## 功能

- **面向代码库的导航**：内置代码图谱，可查询定义、引用、调用关系、接口实现和修改影响；Go 使用 `go/types` 解析。
- **灵活选择模型**：预置 DeepSeek、小米 MiMo、Kimi 和通义千问，也支持自定义 OpenAI 兼容接口。flash / pro 可分别配置，并根据任务进行本地路由。
- **从对话到任务执行**：使用 Todo 跟踪顺序任务，用 Plan DAG 并行处理独立子任务，或用 JavaScript Workflow 保存可重复运行的流程。
- **三种使用入口**：终端交互、浏览器 Web 面板，以及适合管道和脚本的 `exec` 命令。
- **可恢复的会话**：保存对话和工具调用，支持多个会话、重启恢复及长上下文压缩。
- **可扩展**：支持 MCP、Skills、文件引用和本地 OCR；首次使用 OCR 时下载所需模型。
- **操作控制**：提供只读、自动和审核三种模式，以及 native / Docker 沙箱选项。

## 快速开始

### 环境要求

- Windows、macOS 或 Linux；从源码构建需要 [Go 1.25.8 或更高版本](https://go.dev/dl/)。
- 一个受支持的模型服务及其 API Key。首次使用本地路由和 OCR 时需要联网下载模型。
- Windows 上，如 ONNX Runtime DLL 初始化失败，请检查与程序架构匹配的 [Microsoft Visual C++ 运行库](https://learn.microsoft.com/cpp/windows/latest-supported-vc-redist)。

### 1. 安装 AxonCode

发布首个稳定版后，可从 [GitHub Releases](https://github.com/Lzcwbcgs/AxonCode/releases/latest) 自动安装。支持 Windows、macOS 和 Linux 的 x64 与 ARM64，使用预编译包无需安装 Go。请先确认信任仓库中的 [PowerShell 脚本](scripts/install.ps1) 或 [Bash 脚本](scripts/install.sh)。

Windows PowerShell

```powershell
& ([scriptblock]::Create((Invoke-RestMethod https://raw.githubusercontent.com/Lzcwbcgs/AxonCode/main/scripts/install.ps1)))
```

macOS / Linux

```bash
curl -fsSL https://raw.githubusercontent.com/Lzcwbcgs/AxonCode/main/scripts/install.sh | bash
```

安装器校验发布包的 SHA256，并将程序目录加入当前用户的 PATH。Windows 默认使用 `%LOCALAPPDATA%\Programs\axoncode`，macOS 和 Linux 默认使用 `~/.local/bin`。重新打开终端，运行 `axoncode --version` 验证。

脚本安装的版本支持 `axoncode update`（兼容 `axoncode upgrade`），会重新安装最新稳定版。运行 `axoncode uninstall` 卸载程序，保留 `~/.axoncode` 中的配置和会话。Unix 上共享的 bin 目录会留在 PATH 中。手动解压或自行编译的版本请用原方式管理。

#### 从源码构建（可选）

```bash
git clone https://github.com/Lzcwbcgs/AxonCode.git
cd AxonCode
```

Windows PowerShell：

```powershell
go build -o axoncode.exe .
```

macOS / Linux：

```bash
go build -o axoncode .
```

也可以查看 [GitHub Releases](https://github.com/Lzcwbcgs/AxonCode/releases)，下载适合自己系统和架构的发布包。

### 2. 在项目目录启动

安装后，在要操作的项目目录运行以下命令。

```bash
cd /path/to/your/project
axoncode
```

Windows PowerShell 中可使用 `cd C:\path\to\your\project`；如果尚未加入 `PATH`，请用构建产物的完整路径启动，例如 `& "C:\path\to\AxonCode\axoncode.exe"`。当前目录即工作区，请将示例路径替换为实际路径。

### 3. 配置模型并开始

首次启动时，选择供应商并填写 API Key。向导会将配置保存到 `~/.axoncode/model.yaml`；之后可以用 `/config` 重新配置。输入一个任务即可开始，例如：

```text
介绍这个项目的结构，并找到处理用户输入的入口。
```

输入 `/help` 查看帮助，输入 `/exit` 退出。输入框中的 `@` 可选择项目内的文件或目录，让模型按需读取。

## 使用指南

### 选择操作模式

| 模式 | 命令 | 行为 |
| --- | --- | --- |
| 审核 | `/review` | 默认模式；写文件和执行 Shell 前需确认 |
| 自动 | `/auto` | 工具调用自动执行 |
| 规划 | `/plan` | 禁用写文件和 Shell，适合只读分析 |

通过 `/sandbox` 选择 `native`、`docker` 或 `off`。默认的 native 沙箱根据操作系统使用可用的隔离机制；不具备相应机制的平台会退回软策略。Docker 模式可通过 `/sandbox docker <镜像>` 指定镜像。

Docker 沙箱按工作区和镜像复用容器。升级后，AxonCode 会保留旧版的 `axoncode-sbx-<工作区哈希>` 容器，以免中断仍在运行的会话。可用 `docker ps -a --filter label=axoncode-sandbox=1` 查看沙箱容器。新版容器名末尾多一段镜像哈希。确认旧容器已无会话使用且不需要保留容器内的数据后，可按容器 ID 依次运行 `docker stop <ID>` 和 `docker rm <ID>`。

### 在浏览器中使用

先在交互界面完成模型配置，然后在项目目录运行：

```bash
axoncode web
```

打开终端输出的带令牌地址，按 `Ctrl+C` 停止服务。默认监听本机随机端口；可通过 `/web-config` 调整绑定地址和端口。Web 面板可以控制会话和本地工具，且使用明文 HTTP，请妥善保管访问地址，仅在可信网络中开放。

普通 `axoncode` 启动终端及已启用的 Web 面板，两者共享任务队列、审批和会话；`axoncode web` 则独立运行，不启动终端界面。

### 在脚本中使用

完成模型配置后，可以执行一次性任务：

```bash
axoncode exec "解释当前项目的目录结构"
cat error.log | axoncode exec "分析这段错误日志"
```

`exec` 将结果输出到标准输出，适合管道和脚本。**它使用自动模式，不会弹出工具操作确认**；运行前请确认任务和工作区。它使用独立的一次性任务，不接管其他进程的会话。

### 管理模型与会话

| 命令 | 用途 |
| --- | --- |
| `/config` | 配置模型供应商和 API Key |
| `/provider` | 切换已配置的供应商 |
| `/model` | 选择自动路由、flash 或 pro；也可输入 `/model flash` |
| `/reasoning` | 分别设置 flash / pro 的推理参数 |
| `/new` / `/sessions` | 创建会话 / 切换已有会话 |
| `/compact` | 手动压缩上下文 |
| `/status` | 显示或隐藏状态栏，也可按 `Ctrl+B` |
| `/lang` | 切换中英文界面 |

### 编排任务

对于多步骤任务，AxonCode 可以用 **Todo** 展示顺序进度；对于相互独立的工作，可以用 **Plan DAG** 根据依赖关系调度并发子 agent。需要重复执行的流程可保存为 Workflow：

```text
/ultracode <描述>      根据描述生成并保存 workflow
/workflows             列出已有 workflow
/workflow <名称>       确认后运行 workflow
```

Workflow 使用 JavaScript 编排，可放在 `.axoncode/workflows/`。通过 `/working-mode` 可切换 `karpathy`、`openspec` 或 `superpowers` 方法论。

## 配置与扩展

### 模型

首次配置支持 DeepSeek、小米 MiMo、Kimi、通义千问及自定义供应商。`~/.axoncode/model.yaml` 中的 flash 和 pro 可以分别指定 `base_url`、`model`、`api_key`、`max_tokens` 和 `context_window`，也可以指向不同供应商。`/config` 配置的供应商会保存到 `~/.axoncode/provider.yaml`，便于通过 `/provider` 切换。

自动路由在本地选择起始模型，不额外调用 LLM；模型未就绪时回退到 flash。可以通过 `/model` 手动指定模型，或通过 `/router-list-pro`、`/router-list-flash` 查看路由样板句，使用对应的 `/router-add-*` 和 `/router-delete-*` 命令调整。路由配置保存在 `~/.axoncode/router.yaml`。

### MCP 与 Skills

在终端中使用 `/mcp-add`、`/mcp-list` 和 `/mcp-delete` 管理 MCP server。Skills 可以放在工作区的 `.axoncode/skills/`，也可以从用户目录下的 `~/.agents/skills/`、`~/.claude/skills/` 和 `~/.axoncode/skills/` 发现。使用 `/skills` 查看已发现的技能。

### 代码图谱与 OCR

代码图谱提供符号定义、引用、调用方、被调用方、接口实现及影响范围等查询。除 Go 外，还支持 TypeScript、JavaScript、Python、Java、Rust、C、C++、C# 等语言。索引在后台构建，文件变更后按需更新。

**可选的 LSP 语义查询**。AxonCode 的发行包不捆绑语言服务器，也不依赖任何编辑器。没有安装语言服务器时，内置代码图谱仍可独立运行。支持的语言服务器可在首次查询时按需安装。语言服务器可能运行项目的构建工具，请仅在可信项目中启用。Docker 模式禁用宿主机 LSP。

在仓库内运行 `axoncode lsp doctor` 可查看 LSP 项目候选、根目录、匹配标记和源文件。CodeGraph 的 `op=projects` 返回启动时的候选，加 `path` 可重新检查指定文件。识别只读，不启动服务、不下载、不执行项目脚本。

启动扫描最多检查 4096 个目录项，每批检查 75 毫秒的总时间预算。扫描沿用图谱的危险根和忽略目录规则，并按完整目录名跳过常见样例目录（如 `examples`、`demo`，保留 `example-app`、`sample-service`）。只有标记和对应源文件同时存在才列为候选。实际查询从文件所在目录逐级向上查找最近的适用标记，最远到工作区根。例如嵌套的 `go.mod` 优先于外层 `go.work`，Java 文件只匹配 Maven 或 Gradle 标记。没有标记的单文件按所在目录匹配。启动扫描截断不影响指定文件查询。C# 按需查找项目标记时，各级目录共用 4096 项的独立预算，预算内找到标记即可确定最近项目根，超限且未命中时会提示无法确定项目根。

运行 `axoncode lsp doctor` 查看每种语言对应的命令、发现路径和配置变量。检查无需 API Key，不启动服务，不验证运行时和项目依赖。默认先查找 `PATH`，再查找 AxonCode 托管的激活版本。也可设置 `AXONCODE_LSP_<命令名>` 指定可执行文件的绝对路径（命令名转大写，连字符改为下划线）。例如 `AXONCODE_LSP_CSHARP_LS` 和 `AXONCODE_LSP_JDTLS`。显式路径无效时会报错。

要验证某个服务能否启动，运行 `axoncode lsp doctor --probe rust-analyzer`，将参数替换为 doctor 列出的服务命令名。该命令只在独立临时目录启动指定服务，不扫描当前项目。Docker 模式或 `AXONCODE_LSP=off` 时禁止探测。`available` 仅表示 LSP 握手和正常退出成功，不保证项目能构建。超时为 20 秒（Java 和 C# 为 60 秒）。退出码 0 表示成功，1 表示探测失败或被禁用，2 表示参数或服务名无效。若提示 `missing-runtime`，请按建议补齐运行时或工具链组件。

| 语言 | 服务器命令 |
| --- | --- |
| Go | `gopls` |
| TypeScript / JavaScript | `typescript-language-server`（另需 TypeScript） |
| Python | `pyright-langserver` |
| Rust | `rust-analyzer` |
| C / C++ | `clangd` |
| Java | `jdtls`（Eclipse JDT LS） |
| C# | `csharp-ls`（需兼容的 .NET SDK） |
| PHP / PHTML | `intelephense` |
| HTML / HTM | `vscode-html-language-server` |
| CSS / SCSS / Less | `vscode-css-language-server` |

Java 的查找顺序为 `AXONCODE_LSP_JDTLS`、`JDTLS_HOME` 下的 `bin/jdtls`、`PATH`、托管版本。请按 JDT LS 发行版要求配置 JDK（`JAVA_HOME`）。每个 Java 服务使用独立的临时索引。Java 和 C# 冷启动较慢，建议先显式查询 `diagnostics`。HTML 和样式文件使用 `vscode-langservers-extracted` 提供的服务器，直接按文件诊断或按行列查询，不依赖图谱索引。HTML 诊断主要针对内嵌样式和脚本。定义、引用等能力取决于各服务器。

**按需安装**。在交互式会话中，首次指定文件执行定义、引用或诊断查询时，AxonCode 会先尝试启动已有服务。找不到可用服务时，确认框会显示版本、来源、运行时和目标目录，默认跳过。安装后会在空项目中验证 LSP 握手，成功才激活并重试原查询。显式指定的路径出错时请修正配置，不会自动替换。打开项目、编辑后的自动诊断、`lsp doctor` 和 `--probe` 都不会触发安装。

| 系统 | 架构 | [gopls v0.21.1](https://pkg.go.dev/golang.org/x/tools/gopls@v0.21.1) | [Eclipse JDT LS 1.54.0](https://download.eclipse.org/jdtls/milestones/1.54.0/) |
| --- | --- | --- | --- |
| Windows | amd64 | 按需安装 | 按需安装 |
| Windows | arm64 | 按需安装 | 手动安装 |
| Linux | amd64 | 按需安装 | 按需安装 |
| Linux | arm64 | 按需安装 | 按需安装 |
| macOS | amd64 | 按需安装 | 按需安装 |
| macOS | arm64 | 按需安装 | 按需安装 |

- gopls 需要 Go 1.25 或更高版本。使用本机 Go、模块代理和缓存，校验固定模块的 `h1` 摘要并启用 Go 校验和数据库，在项目外编译。JDT LS 需要 JDK 21 或更高版本，优先使用 `JAVA_HOME`，下载 Eclipse 归档并校验固定 SHA-256，直接由 Java 启动。缺少适配的发行包、校验信息或运行时，请按上文配置可执行文件。
**实验性安装支持**。以下新增服务尚未完成真实安装验证。上表中的 Go、Java 仅在 Windows amd64 上验证过完整安装流程。表中列出安装器会尝试的平台，实际安装还取决于上游发行包、校验信息和本机环境。六个平台指上表中的系统与架构组合。

| 语言 | 固定版本 | 运行时与安装来源 | 平台 |
| --- | --- | --- | --- |
| Python | pyright 1.1.405 | Node.js 20+、npm 9+ | 六个平台 |
| TypeScript / JavaScript | typescript-language-server 4.3.4、typescript 5.8.3 | Node.js 20+、npm 9+ | 六个平台 |
| HTML / CSS / SCSS / Less | vscode-langservers-extracted 4.10.0 | Node.js 20+、npm 9+ | 六个平台 |
| Rust | rust-analyzer 2025-12-15 | Rust、Cargo，GitHub Releases | 六个平台，Linux 使用 GNU 发行包 |
| C / C++ | clangd 21.1.8 | GitHub Releases | Windows 和 Linux amd64、macOS 双架构 |
| C# | csharp-ls 0.16.0 | .NET SDK 8+、.NET 8 运行时，NuGet | 六个平台 |
| PHP / PHTML | intelephense 1.14.4 | Node.js 20+、npm 9+ | 六个平台，需交互确认许可 |

- npm 在独立目录生成锁文件，仅接受 npm 官方源及带 SHA-512 完整性信息的依赖。使用 `npm ci` 安装并禁用生命周期脚本。清单记录锁文件 SHA-256。HTML 和 CSS 分别按需安装，TypeScript 和 JavaScript 复用同一服务。
- Rust 和 C/C++ 默认提供手动安装指引。当前未内置独立核实的发行包摘要。若已从可信渠道取得摘要，可将 `AXONCODE_LSP_RUST_ANALYZER_SHA256` 或 `AXONCODE_LSP_CLANGD_SHA256` 设为 `版本/发行包文件名=64位十六进制摘要`。请保留该配置供后续发现托管版本。仅接受对应平台、版本的预定义文件名，安装时不从 GitHub 查询摘要。
- C# 验证 NuGet 包签名后从隔离的本地源安装。PHP 需要单独确认 Intelephense 许可，即使设置 `allow` 也不会在非交互模式安装。
- `AXONCODE_LSP_INSTALL=ask` 为默认值。跳过或安装失败后，同一工作区会话不会重复询问或自动下载该版本。重新打开工作区可重试。非交互会话不等待确认，也不自动下载。仅在信任项目和安装来源时设置 `AXONCODE_LSP_INSTALL=allow` 预先授权，设置 `off` 禁止安装。Docker 模式和 `AXONCODE_LSP=off` 优先于授权。
- 托管目录为 `~/.axoncode/lsp/<服务>/<系统>-<架构>/`。每个目录的 `manifest.json` 记录激活实例和版本历史，包括来源、摘要、运行时、入口和安装时间。并发安装通过文件锁串行化。失败时保留原激活记录，不修改系统 PATH、已有服务或项目文件。

**管理托管版本**。在交互终端输入 `/lsp`，用 ↑↓ 选择服务，Enter 查看操作和预览，Esc 返回。确认页默认选中取消，长预览可用 PgUp/PgDn 翻页。也可以直接运行 `axoncode /lsp` 或 `axoncode lsp` 打开数字菜单，无需配置模型。两个入口共享相同的版本清单和确认流程。

- 服务列表区分托管、未安装、PATH 和显式路径。后两类只读。外部服务优先启动，同名托管版本仍可独立管理。选择托管服务可查看来源、摘要和运行时，检查环境、固定或解除固定、升级、回滚、卸载和清理缓存。
- 安装和升级仅提供内置清单里的版本。当前额外提供 gopls v0.23.0（Go 1.26+）、Pyright 1.1.407 和 typescript-language-server 4.4.0。固定当前版本后，批量升级会跳过该服务。要切换版本，先解除固定。
- 升级和回滚均在临时空项目验证握手，成功后才切换。新启动的进程使用新版本，已运行的进程继续使用原版本。批量操作逐项执行并报告结果。其他会话改变清单后需要重新预览。
- 清理会删除中断的安装和闲置历史，保留当前版本、上一次激活的版本和使用中的版本。卸载会移除该服务的全部托管版本；若仍有会话在使用，请先关闭相关会话。删除失败的目录会记录在清单中，可通过清理缓存重试。卸载后可重新安装。

Agent 通过同一个 `CodeGraph` 工具查询。只给名称时沿用图谱；给出文件时可先由图谱定位唯一定义，再由 LSP 区分同名符号。也可以直接指定使用位置。

```json
{"op":"refs","name":"Manager.Close","path":"internal/lsp/manager.go"}
{"op":"def","path":"main.go","line":42,"name":"Open"}
{"op":"diagnostics","path":"main.go"}
```

行号从 1 开始。同一行有多个同名符号时，用从 1 开始的 UTF-16 列号 `column` 指定位置。LSP 不可用时，带名称的 `def` / `refs` 会注明回退到全局图谱；诊断不可用时返回原因。诊断仅针对指定文件，不能替代构建和测试。

默认首次语义查询后复用该语言服务器，Agent 的 `Write` / `Update` 成功后会尝试附带最多 8 条错误或警告。设 `AXONCODE_LSP=on` 可从首次编辑开始自动检查，设 `AXONCODE_LSP=off` 可完全关闭。自动检查有 3 秒预算，未附带诊断不代表没有错误。

每个工作区默认最多同时运行 4 个语言服务器（`AXONCODE_LSP_MAX_SERVERS`），空闲 10 分钟后回收（`AXONCODE_LSP_IDLE_TIMEOUT`，可设为 `90s`、`5m` 等）。达到上限时，优先从没有排队请求的空闲服务中回收最久未使用的一个。如果所有空闲服务都有请求，仍会为更早排队的项目腾出名额。全部忙碌时排队。回收后，默认由下一次显式查询重新启动。启动失败、连接断开或请求传输超时导致服务被强制终止后，该服务在对应项目根暂停重试 5 秒。通过 CodeGraph 的 `op=projects` 可查看服务状态、排队数和可重试时间。

同一服务和项目根的请求按顺序执行，排队时间计入等待预算。看到“诊断准备中”时，可稍后显式查询 `diagnostics`。如果服务器只推送不带版本号的诊断，客户端仅在该文件首次打开时接受这类结果，以免回放旧错误。若首次打开用于定义或引用查询，后续诊断也需要版本号。

OCR 使用 PaddleOCR 识别图片中的文字。首次使用时下载模型和字典，之后可离线识别；ONNX Runtime 也可能按需下载。OCR 提取的是文字，不能替代完整的多模态视觉理解。

## 数据存储

配置、API Key、MCP 配置、会话记录和模型缓存保存在用户目录的 `~/.axoncode/` 下。会话按工作区保存，包含用于恢复的完整历史和用于搜索的文本日志；长对话会进行上下文压缩。请注意保护配置文件中的密钥。

卸载时删除可执行文件即可。如需同时删除配置和历史记录，请先备份需要的数据，再删除 `~/.axoncode/`。

## 开发

### 提交前验证

在仓库根目录运行以下命令。基础测试使用本地模拟服务，无需 API Key、IDE 或语言服务器。

```bash
gofmt -l .
go mod verify
go vet ./...
go build ./...
go test -short -count=1 -timeout 5m ./...
```

`gofmt -l` 应无输出。可用 `gofmt -w 文件名` 修正格式。Linux 上可进一步检查并发和覆盖率，竞态检测需要启用 CGO 并安装 C 编译器。

```bash
GORACE=atexit_sleep_ms=0 go test -race -short -count=1 -timeout 10m ./...
go test -short -coverprofile=coverage.out ./...
go tool cover -html=coverage.out
```

去掉 `-short` 可运行本机模型和真实 LSP 集成测试，可能下载模型。使用 `-v` 查看跳过原因。真实 API 测试需要单独启用，例如配置模型后设置 `AXON_LIVE_GOAL=1`，再执行 `go test -v ./app -run TestLiveGoal`，会消耗模型额度。

### 持续集成

普通 PR 通过 `go test -short` 离线检查 LSP 协议，包括 UTF-16 定位、空格路径、推送和拉取诊断、过期消息及取消请求。无需安装 IDE 或语言服务器。

在 Actions 手动运行 [LSP runtime matrix](.github/workflows/lsp.yml) 可验证真实服务器。Go、Java、TypeScript 在 Linux amd64、Windows amd64 和 macOS arm64 上运行。Rust、C、C++ 和 C#（.NET SDK 8.0.408）另在 Linux amd64 上运行。每项用错误代码和正确代码分别验证诊断。服务缺失、测试未执行或跳过均会导致该项失败。Summary 显示实际平台、工具版本、结果和未覆盖范围。Linux 和 Windows 的 arm64 目标仅做交叉编译。

本地单项复现可在 Bash 执行 `AXON_TEST_LSP_MATRIX=go go test -count=1 -v -run '^TestLSPMatrix$' ./internal/lsp`。可选值为 `go`、`java`、`typescript`、`rust`、`c`、`cpp`、`csharp`。Java 和 TypeScript 会在临时目录联网安装锁定的服务器。Rust 需要设置工作流指定的 `RUSTUP_TOOLCHAIN` 并安装对应的 rust-analyzer 组件。其余用例从 PATH 查找服务器并校验[仓库版本](internal/lsp/registry.go)。C# 使用 `dotnet tool install --tool-path` 安装的 csharp-ls，指定 `DOTNET_SDK` 可复现 CI 的 SDK 选择，未指定时使用本机兼容 SDK。

[CI](https://github.com/Lzcwbcgs/AxonCode/actions/workflows/ci.yml) 在分支推送和 PR 创建、更新、重新打开时运行。同仓库已有 PR 的功能分支由 PR 检查覆盖。仅修改根目录 README、贡献指南、文档目录中的 Markdown 或 Issue 模板时只运行范围判断和汇总。内嵌 Skill 变更仍执行完整检查。手动运行可强制全量验证，并选跑 golangci-lint。

| 检查 | 范围 |
| --- | --- |
| 原生测试与构建 | Linux、Windows、macOS 执行静态分析、基础测试、完整版本及纯 exec 构建。Linux 另测 `no_tui` 和 `no_web` |
| Linux 专项 | 格式、依赖校验、竞态检测、覆盖率 |
| 交叉编译 | 关闭 CGO，编译 Linux、Windows、macOS 的 amd64 和 arm64 产物，仅验证编译链接 |

在 Actions 的 Summary 查看结果，Artifacts 保留 Linux 覆盖率报告和失败测试日志 7 天。首次运行后，管理员可在 GitHub 的 **Settings → Rules → Rulesets** 中为 `main` 启用 **Require status checks to pass**，选择 GitHub Actions 的 **CI result** 作为必需检查。该汇总检查也会在纯文档 PR 上返回结果。

### 发布版本

在 [Actions → release](https://github.com/Lzcwbcgs/AxonCode/actions/workflows/release.yml) 选择 **Run workflow**，测试通过后可下载 `axoncode-preview` 试用。手动运行不会创建 Release。

正式发布前先确认版本号未使用。以下示例从已提交的 main 发布 `v0.1.0`。

```bash
git push origin main
git tag -a v0.1.0 -m "AxonCode v0.1.0"
git push origin v0.1.0
```

推送标签会复用 CI 的 Linux、Windows 和 macOS 原生检查。通过后 GoReleaser 自动发布六个压缩包及 `checksums.txt`。使用 `v0.1.0-rc.1` 这样的标签发布预览版，默认安装器只查询稳定版。需要指定版本时，在仓库根目录运行 `bash scripts/install.sh --version v0.1.0-rc.1` 或 `.\scripts\install.ps1 -Version v0.1.0-rc.1`。发布后在新终端执行 `axoncode --version` 核对版本号和提交。

默认构建包含终端和 Web 入口。可使用 `go build -tags no_tui .` 排除终端界面，或使用 `go build -tags no_web .` 排除 Web 界面。

| 目录 | 职责 |
| --- | --- |
| `agent/` | 模型交互、工具循环、路由和任务调度 |
| `app/`、`cli/`、`tui/`、`web/` | 应用核心及不同交互入口 |
| `tools/`、`codegraph/`、`ocr/` | 工具、代码图谱及本地 OCR |
| `config/`、`session/` | 模型配置与会话持久化 |
| `mcp/`、`skill/`、`workflow/` | MCP、技能与工作流 |

欢迎通过 [Issues](https://github.com/Lzcwbcgs/AxonCode/issues) 反馈问题或提出建议，也欢迎提交 Pull Request。提交问题时请尽量附上操作系统、版本、复现步骤及错误信息，并移除 API Key 等敏感数据。

## 致谢与许可证

AxonCode 基于 itmisx 的 [deepx-code](https://github.com/itmisx/deepx-code) 二次开发，面向 Windows 做了适配并重构了终端界面。原项目版权声明保留在 [LICENSE](LICENSE) 中。

本项目采用 [MIT License](LICENSE)。
