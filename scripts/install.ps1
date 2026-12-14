# axoncode one-click installer (Windows / PowerShell)
#
# Usage:
#   Default repository: Lzcwbcgs/AxonCode
#
# 直接运行(克隆仓库后):
#   .\scripts\install.ps1
#   .\scripts\install.ps1 -Version v0.1.0
#   .\scripts\install.ps1 -Prefix "C:\Tools\axoncode"
#   .\scripts\install.ps1 -FromSource
#
# 环境变量覆盖(`irm | iex` 模式下无法传参,只能用 env):
#   $env:AXONCODE_VERSION="v0.1.0"; irm .../install.ps1 | iex
#   $env:AXONCODE_PREFIX="C:\Tools";  irm .../install.ps1 | iex
#   $env:AXONCODE_FROM_SOURCE="1";   irm .../install.ps1 | iex

[CmdletBinding()]
param(
    [string]$Version    = $env:AXONCODE_VERSION,
    [string]$Prefix     = $env:AXONCODE_PREFIX,
    [switch]$FromSource = [bool]$env:AXONCODE_FROM_SOURCE,
    # 下载来源 github(默认)/ gitee —— 国内用户用 gitee 加速:
    #   $env:SOURCE='gitee'; irm .../install.ps1 | iex
    [string]$Source     = $(if ($env:SOURCE) { $env:SOURCE } else { $env:AXONCODE_SOURCE })
)

$ErrorActionPreference = 'Stop'

# ---------------------------------------------------------------------------
# 固定配置
# ---------------------------------------------------------------------------
$Owner   = $env:AXONCODE_OWNER
$Repo    = if ($env:AXONCODE_REPO)  { $env:AXONCODE_REPO }  else { 'AxonCode' }
$BinName = 'axoncode.exe'
if (-not $Owner) { $Owner = 'Lzcwbcgs' }

if (-not $Source) { $Source = 'github' }
switch ($Source) {
    'github' {
        $GitHost     = 'github.com'
        $ReleaseApi  = "https://api.github.com/repos/$Owner/$Repo/releases/latest"
        $DlBase      = "https://github.com/$Owner/$Repo/releases/download"
        $ReleasePage = "https://github.com/$Owner/$Repo/releases"
    }
    'gitee' {
        # Gitee 兼容 GitHub 的 release 下载 URL 格式;版本查询走 Gitee v5 OpenAPI。
        $GitHost     = 'gitee.com'
        $ReleaseApi  = "https://gitee.com/api/v5/repos/$Owner/$Repo/releases/latest"
        $DlBase      = "https://gitee.com/$Owner/$Repo/releases/download"
        $ReleasePage = "https://gitee.com/$Owner/$Repo/releases"
    }
    default {
        Write-Host "[ERROR] Unknown SOURCE: $Source (用 github 或 gitee)" -ForegroundColor Red
        throw "Installation failed"
    }
}

if (-not $Prefix) { $Prefix = Join-Path $env:LOCALAPPDATA 'Programs\axoncode' }

# ---------------------------------------------------------------------------
# 日志
# ---------------------------------------------------------------------------
function Write-Step    ($msg) { Write-Host "`n==> $msg" -ForegroundColor Blue }
function Write-Info    ($msg) { Write-Host "[INFO]  $msg" -ForegroundColor Cyan }
function Write-Ok      ($msg) { Write-Host "[OK]    $msg" -ForegroundColor Green }
function Write-WarnMsg ($msg) { Write-Host "[WARN]  $msg" -ForegroundColor Yellow }
function Write-Err     ($msg) { Write-Host "[ERROR] $msg" -ForegroundColor Red }

# ---------------------------------------------------------------------------
# Banner
# ---------------------------------------------------------------------------
Write-Host ""
Write-Host "  +-----------------+" -ForegroundColor Cyan
Write-Host "  |     axoncode       |   终端里的 AI 代码助手" -ForegroundColor Cyan
Write-Host "  +-----------------+   $GitHost/$Owner/$Repo" -ForegroundColor Cyan
Write-Host ""

# ---------------------------------------------------------------------------
# Step 1: 检测架构
# ---------------------------------------------------------------------------
Write-Step "Detecting platform"

$archRaw = $env:PROCESSOR_ARCHITECTURE
if ($env:PROCESSOR_ARCHITEW6432) { $archRaw = $env:PROCESSOR_ARCHITEW6432 }

switch ($archRaw) {
    'AMD64' { $Arch = 'amd64' }
    'ARM64' { $Arch = 'arm64' }
    default {
        Write-Err "Unsupported architecture: $archRaw"
        throw "Installation failed"
    }
}


Write-Ok "Platform: windows/$Arch"

$BinDir = $Prefix
$BinPath = Join-Path $BinDir $BinName

# ---------------------------------------------------------------------------
# Step 2: 工具检查 + 从源码分支
# ---------------------------------------------------------------------------
# Windows may briefly keep a handle open after a process exits or a file is copied.
function Move-AxonBinary([string]$From, [string]$To) {
    for ($attempt = 0; ; $attempt++) {
        try {
            [IO.File]::Move($From, $To)
            return
        } catch {
            $code = $_.Exception.GetBaseException().HResult -band 0xffff
            if ($code -notin 5, 32, 33 -or $attempt -ge 12) { throw }
            Start-Sleep -Milliseconds ([Math]::Min(500, 50 * ($attempt + 1)))
        }
    }
}

function Install-AxonBinary([string]$File) {
    # Probe the extracted copy, never the file we are about to rename.
    $reported = & $File --version
    if ($LASTEXITCODE -ne 0 -or $reported -notlike 'AxonCode *') { throw "Invalid AxonCode executable" }
    $staged = Join-Path $BinDir ("axon-" + [guid]::NewGuid() + ".exe")
    $backup = "$BinPath.bak"
    try {
        Copy-Item -LiteralPath $File -Destination $staged
        $previous = Test-Path -LiteralPath $BinPath
        if ($previous) {
            [IO.File]::Delete($backup)
            Move-AxonBinary $BinPath $backup
        }
        try {
            Move-AxonBinary $staged $BinPath
        } catch {
            if ($previous) { Move-AxonBinary $backup $BinPath }
            throw
        }
    } finally {
        Remove-Item -LiteralPath $staged -ErrorAction SilentlyContinue
    }
}

if ($FromSource) {
    Write-Step "Building from source"
    foreach ($cmd in @('git', 'go')) {
        if (-not (Get-Command $cmd -ErrorAction SilentlyContinue)) {
            Write-Err "需要 ``$cmd``,请先安装。go: https://go.dev/dl/  git: https://git-scm.com/download/win"
            throw "Installation failed"
        }
    }
    $goVer = (& go version) -replace '^go version go([\d.]+).*', '$1'
    Write-Info "Found Go $goVer"

    $tmp = New-Item -ItemType Directory -Path (Join-Path $env:TEMP "axoncode-build-$([guid]::NewGuid().ToString('N'))") -Force
    try {
        Write-Info "Cloning $Owner/$Repo into $tmp..."
        & git clone --depth=1 "https://$GitHost/$Owner/$Repo.git" (Join-Path $tmp $Repo) | Out-Null
        if ($LASTEXITCODE -ne 0) { throw "git clone failed" }
        Push-Location (Join-Path $tmp $Repo)
        try {
            Write-Info "Running go build..."
            $builtinVer = Get-Date -Format 'yyyyMMddHHmmss'  # 注入内嵌 skill 版本号,触发安装后自动刷新
            & go build -trimpath -ldflags="-s -w -X axoncode/skill.builtinVersion=$builtinVer" -o $BinName .
            if ($LASTEXITCODE -ne 0) { throw "go build failed" }
            New-Item -ItemType Directory -Path $BinDir -Force | Out-Null
            Install-AxonBinary (Join-Path (Get-Location) $BinName)
            Write-Ok "Built and installed: $BinPath"
        } finally {
            Pop-Location
        }
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }
}
else {
    # ---------------------------------------------------------------------------
    # Step 3: 解析版本
    # ---------------------------------------------------------------------------
    Write-Step "Resolving version"
    if (-not $Version) {
        Write-Info "Querying latest release from $Source..."
        try {
            $rel = Invoke-RestMethod -Uri $ReleaseApi `
                                      -Headers @{ 'Accept' = 'application/json' } `
                                      -UseBasicParsing -TimeoutSec 15
            $Version = $rel.tag_name
        } catch {
            Write-WarnMsg "Release API: $($_.Exception.Message)"
        }
        if (-not $Version -and $Source -eq 'github') {
            Write-Info "Checking GitHub release redirect..."
            $page = Invoke-WebRequest -Uri "$ReleasePage/latest" -Method Head -UseBasicParsing -TimeoutSec 15
            # Windows PowerShell 5.1 and PowerShell 7 expose different HTTP response types.
            $uri = $page.BaseResponse.ResponseUri
            if (-not $uri) { $uri = $page.BaseResponse.RequestMessage.RequestUri }
            $prefixUrl = "$ReleasePage/tag/"
            if ($uri -and $uri.AbsoluteUri.StartsWith($prefixUrl, [StringComparison]::OrdinalIgnoreCase)) {
                $Version = $uri.AbsoluteUri.Substring($prefixUrl.Length)
            }
        }
    }
    if (-not $Version) {
        Write-Err "未能确定版本号"
        throw "Installation failed"
    }
    if ($Version -cnotmatch '^v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?$') { throw "Invalid tag: $Version" }
    Write-Ok "Version: $Version"

    # ---------------------------------------------------------------------------
    # Step 4: 下载 + 校验
    # ---------------------------------------------------------------------------
    Write-Step "Downloading release asset"

    # goreleaser v2 的 {{.Version}} 不含 v 前缀,产物名 e.g. axoncode_0.1.0_windows_amd64.zip
    # URL 路径里的 tag 仍保留 v 前缀。
    # 注意:asset 前缀来自 goreleaser 的 project_name(axoncode),不是 GitHub 仓库名(AxonCode)。
    $versionNoV = $Version -replace '^v', ''
    $assetPrefix = $BinName -replace '\.exe$', ''
    $asset = "${assetPrefix}_${versionNoV}_windows_${Arch}.zip"
    $url   = "$DlBase/$Version/$asset"
    $tmp   = New-Item -ItemType Directory -Path (Join-Path $env:TEMP "axoncode-install-$([guid]::NewGuid().ToString('N'))") -Force
    $zipPath = Join-Path $tmp $asset
    $sumsPath = Join-Path $tmp 'checksums.txt'

    try {
        Write-Info "URL: $url"
        try {
            Invoke-WebRequest -Uri $url -OutFile $zipPath -UseBasicParsing
        } catch {
            Write-Err "下载失败: $($_.Exception.Message)"
            Write-Info "在浏览器查看可用资产: $ReleasePage/tag/$Version"
            throw "Installation failed"
        }
        Write-Ok "Downloaded: $([math]::Round((Get-Item $zipPath).Length / 1MB, 2)) MB"

        Invoke-WebRequest -Uri "$DlBase/$Version/checksums.txt" -OutFile $sumsPath -UseBasicParsing -ErrorAction Stop
        $pattern = '^([a-fA-F0-9]{64})\s+\*?' + [regex]::Escape($asset) + '$'
        $hashes = @(foreach ($line in Get-Content -LiteralPath $sumsPath) {
            if ($line -cmatch $pattern) { $Matches[1] }
        })
        if ($hashes.Count -ne 1 -or (Get-FileHash -LiteralPath $zipPath -Algorithm SHA256).Hash -ne $hashes[0]) {
            throw "Missing, duplicate or incorrect SHA256 for $asset"
        }
        Write-Ok "Checksum OK"

        # Step 5: 解压 + 安装
        # ---------------------------------------------------------------------------
        Write-Step "Installing to $BinDir"

        $extract = Join-Path $tmp 'extracted'
        Expand-Archive -Path $zipPath -DestinationPath $extract -Force
        $binSrc = Get-ChildItem -Path $extract -Recurse -Filter $BinName -File | Select-Object -First 1
        if (-not $binSrc) {
            Write-Err "解压后未找到 $BinName"
            throw "Installation failed"
        }

        New-Item -ItemType Directory -Path $BinDir -Force | Out-Null
        Install-AxonBinary $binSrc.FullName
        Write-Ok "Installed: $BinPath"
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }
}

# ---------------------------------------------------------------------------
# Step 5.5: 记录安装来源
# `axoncode upgrade` / 应用内升级检查据此决定回 GitHub 还是 Gitee(查版本 API + 重跑哪个源的脚本)。
# ---------------------------------------------------------------------------
Set-Content -LiteralPath "$BinPath.managed" -Value '1' -Encoding ascii
$axoncodeDir = Join-Path $env:USERPROFILE '.axoncode'
New-Item -ItemType Directory -Path $axoncodeDir -Force | Out-Null
Set-Content -Path (Join-Path $axoncodeDir '.upgrade_source') -Value $Source -Encoding ascii -NoNewline

# ---------------------------------------------------------------------------
# Step 6: 持久化 PATH(User 级,不污染系统)
# ---------------------------------------------------------------------------
Write-Step "Setting up PATH"

$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
$userPathDirs = if ($userPath) { $userPath -split ';' | Where-Object { $_ } } else { @() }

if ($userPathDirs -contains $BinDir) {
    Write-Ok "$BinDir 已在 User PATH"
} else {
    $newPath = (@($userPathDirs) + $BinDir) -join ';'
    [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
    Write-Ok "已加入 User PATH(新开终端生效)"
    Set-Content -LiteralPath "$BinPath.path-added" -Value '1' -Encoding ascii
}
if (($env:Path -split ';') -notcontains $BinDir) { $env:Path = "$BinDir;$env:Path" }

# ---------------------------------------------------------------------------
# Step 7: 验证
# ---------------------------------------------------------------------------
Write-Step "Verifying"

if (Test-Path $BinPath) {
    try {
        $ver = & $BinPath --version 2>$null
        if (-not $ver) { $ver = "$BinName 可执行" }
        Write-Ok $ver
    } catch {
        Write-Ok "$BinName 已就位"
    }
} else {
    Write-Err "$BinPath 不存在"
    throw "Installation failed"
}

# ---------------------------------------------------------------------------
# Done
# ---------------------------------------------------------------------------
Write-Host ""
Write-Host "axoncode 安装完成!" -ForegroundColor Green
Write-Host ""
Write-Host "  下一步:"
Write-Host "    1. 新开 PowerShell / Windows Terminal(让 PATH 生效)"
Write-Host "    2. 运行: axoncode"
Write-Host "       首次启动会引导你配置 API key(写入 %USERPROFILE%\.axoncode\model.yaml)"
Write-Host ""
Write-Host "  卸载请运行 axoncode uninstall"
Write-Host ""
