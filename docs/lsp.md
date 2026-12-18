# 代码图谱与 LSP 语义查询指南

AxonCode 内置多语言代码图谱，可独立运行，无需安装 IDE 或语言服务器。在需要更精确的类型级语义分析与编译诊断时，可按需启用并托管 10 种语言的 LSP 服务。

> [!NOTE]
> 语言服务器可能会运行项目的构建工具，请仅在可信项目中启用。Docker 沙箱模式下会禁用宿主机 LSP。

## 支持的语言服务器

| 语言 | 服务器命令 | 备注 |
| --- | --- | --- |
| Go | `gopls` | Go 1.25+ |
| TypeScript / JavaScript | `typescript-language-server` | 另需 TypeScript |
| Python | `pyright-langserver` | Node.js 20+ / npm 9+ |
| Rust | `rust-analyzer` | Rust / Cargo |
| C / C++ | `clangd` | — |
| Java | `jdtls`（Eclipse JDT LS） | 需配置兼容 JDK（`JAVA_HOME`） |
| C# | `csharp-ls` | 需兼容的 .NET SDK |
| PHP / PHTML | `intelephense` | 需交互确认许可 |
| HTML / HTM | `vscode-html-language-server` | 来自 `vscode-langservers-extracted` |
| CSS / SCSS / Less | `vscode-css-language-server` | 来自 `vscode-langservers-extracted` |

## 项目发现与环境诊断（`lsp doctor`）

在仓库内运行以下命令查看 LSP 项目候选、根目录、匹配标记、源文件以及可执行文件发现路径：

```bash
axoncode lsp doctor
```

- 识别完全只读，无需 API Key，不启动服务、不下载、不执行项目脚本。
- 默认优先查找 `PATH`，再查找 AxonCode 托管的激活版本。
- 可通过 `AXONCODE_LSP_<命令名>` 指定可执行文件绝对路径（命令名转大写，连字符改为下划线），例如 `AXONCODE_LSP_CSHARP_LS`、`AXONCODE_LSP_JDTLS`。显式路径无效时会报错。
- Java 查找顺序：`AXONCODE_LSP_JDTLS` → `JDTLS_HOME/bin/jdtls` → `PATH` → 托管版本。每个 Java 服务使用独立的临时索引。
- 启动扫描最多检查 4096 个目录项，每批检查 75ms 时间预算；沿用图谱的危险根和忽略目录规则，按完整目录名跳过常见样例目录（如 `examples`、`demo`，保留 `example-app`、`sample-service`）。只有标记和对应源文件同时存在才列为候选。实际查询从文件所在目录逐级向上查找最近适用标记（例如嵌套的 `go.mod` 优先于外层 `go.work`）。C# 按需查找项目标记时，各级目录共用 4096 项独立预算。

### 探测单个服务能否正常启动

```bash
axoncode lsp doctor --probe rust-analyzer
```

- 仅在独立临时目录启动指定服务，不扫描当前项目；Docker 模式或 `AXONCODE_LSP=off` 时禁止探测。
- `available` 仅表示 LSP 握手和正常退出成功，不保证项目能构建。超时为 20 秒（Java 和 C# 为 60 秒）。
- 退出码：`0` 成功，`1` 探测失败或被禁用，`2` 参数或服务名无效。若提示 `missing-runtime`，请按建议补齐运行时或工具链组件。

## 按需安装与版本托管

在交互式会话中，首次指定文件执行定义、引用或诊断查询时，若本地找不到可用服务，会弹出确认框展示版本、来源、运行时和目标目录（默认跳过）。安装后会在临时空项目中验证 LSP 握手，成功才激活并重试原查询。

> 打开项目、编辑后的自动诊断、`lsp doctor` 和 `--probe` 都不会触发安装。

### 已验证与实验性安装矩阵

| 系统 | 架构 | [gopls v0.21.1](https://pkg.go.dev/golang.org/x/tools/gopls@v0.21.1) | [Eclipse JDT LS 1.54.0](https://download.eclipse.org/jdtls/milestones/1.54.0/) |
| --- | --- | --- | --- |
| Windows | amd64 | 按需安装 | 按需安装 |
| Windows | arm64 | 按需安装 | 手动安装 |
| Linux | amd64 | 按需安装 | 按需安装 |
| Linux | arm64 | 按需安装 | 按需安装 |
| macOS | amd64 | 按需安装 | 按需安装 |
| macOS | arm64 | 按需安装 | 按需安装 |

- **gopls** 需要 Go 1.25+，使用本机 Go、模块代理和缓存，校验固定模块的 `h1` 摘要并启用 Go 校验和数据库，在项目外编译。
- **JDT LS** 需要 JDK 21+，优先使用 `JAVA_HOME`，下载 Eclipse 归档并校验固定 SHA-256，直接由 Java 启动。

以下为实验性安装支持（上表 Go、Java 仅在 Windows amd64 完成完整真实安装验证，其余平台视上游发行包、校验信息和本机环境而定）：

| 语言 | 固定版本 | 运行时与安装来源 | 平台 |
| --- | --- | --- | --- |
| Python | pyright 1.1.405 | Node.js 20+、npm 9+ | 全部 6 平台 |
| TypeScript / JavaScript | typescript-language-server 4.3.4、typescript 5.8.3 | Node.js 20+、npm 9+ | 全部 6 平台 |
| HTML / CSS / SCSS / Less | vscode-langservers-extracted 4.10.0 | Node.js 20+、npm 9+ | 全部 6 平台 |
| Rust | rust-analyzer 2025-12-15 | Rust、Cargo，GitHub Releases | 全部 6 平台（Linux 使用 GNU 发行包） |
| C / C++ | clangd 21.1.8 | GitHub Releases | Windows/Linux amd64、macOS 双架构 |
| C# | csharp-ls 0.16.0 | .NET SDK 8+、.NET 8 运行时，NuGet | 全部 6 平台 |
| PHP / PHTML | intelephense 1.14.4 | Node.js 20+、npm 9+ | 全部 6 平台（需交互确认许可） |

**安全与安装策略细节**：

- npm 服务在独立目录生成锁文件，仅接受 npm 官方源及带 SHA-512 完整性信息的依赖，使用 `npm ci` 安装并禁用生命周期脚本。
- Rust 和 C/C++ 默认提供手动安装指引；若已从可信渠道取得摘要，可设置 `AXONCODE_LSP_RUST_ANALYZER_SHA256` 或 `AXONCODE_LSP_CLANGD_SHA256` 为 `版本/发行包文件名=64位十六进制摘要`。
- C# 验证 NuGet 包签名后从隔离的本地源安装；PHP 需要单独确认 Intelephense 许可（即使设为 `allow` 也不在非交互模式安装）。
- `AXONCODE_LSP_INSTALL=ask` 为默认值；仅在信任项目和安装来源时可设为 `allow` 预先授权，设为 `off` 禁止安装。
- 托管目录为 `~/.axoncode/lsp/<服务>/<系统>-<架构>/`，通过 `manifest.json` 记录版本与摘要，文件锁串行化并发安装，失败时保留原激活记录，不修改系统 `PATH`。

### 管理托管版本（`/lsp`）

在交互终端输入 `/lsp`，或直接运行 `axoncode lsp`（无需配置模型）即可打开版本管理菜单：

- 区分托管、未安装、`PATH` 和显式路径（后两类只读；外部服务优先启动）。
- 支持查看来源/摘要/运行时、检查环境、固定/解除固定版本、升级、回滚、卸载与清理缓存。
- 升级和回滚均在临时空项目验证握手成功后才切换；内置清单额外提供 `gopls v0.23.0`（Go 1.26+）、`Pyright 1.1.407`、`typescript-language-server 4.4.0`。

## Agent 查询与诊断闭环

Agent 通过统一的 `CodeGraph` 工具进行查询：

```json
{"op":"refs","name":"Manager.Close","path":"internal/lsp/manager.go"}
{"op":"def","path":"main.go","line":42,"name":"Open"}
{"op":"diagnostics","path":"main.go"}
```

- 行号与 UTF-16 列号均从 1 开始；LSP 不可用时，带名称的 `def` / `refs` 自动回退到内置图谱并注明。
- 首次语义查询后复用语言服务器，Agent 的 `Write` / `Update` 成功后会在 3 秒预算内尝试附带最多 8 条错误或警告。
- 设置 `AXONCODE_LSP=on` 可从首次编辑起自动检查；设置 `AXONCODE_LSP=off` 完全关闭。
- Java 和 C# 冷启动较慢，建议先显式查询 `diagnostics`。HTML 诊断主要针对内嵌样式和脚本。

## 并发控制与进程回收

- 每个工作区默认最多同时运行 4 个语言服务器（`AXONCODE_LSP_MAX_SERVERS`），空闲 10 分钟后自动回收（`AXONCODE_LSP_IDLE_TIMEOUT`，支持如 `90s`、`5m`）。
- 达到上限时优先回收无排队请求的最久未使用空闲服务；同一服务和项目根的请求按顺序执行。
- 启动失败、连接断开或传输超时强制终止后，该服务在对应项目根暂停重试 5 秒。可通过 `CodeGraph` 的 `op=projects` 查看服务状态、排队数与可重试时间。
