# Run in an isolated PowerShell process. Downloads and the user PATH are simulated.
$ErrorActionPreference = 'Stop'
Import-Module Microsoft.PowerShell.Utility
$env:USERPROFILE = $env:AXON_TEST_HOME
$env:LOCALAPPDATA = $env:AXON_TEST_HOME
$env:PROCESSOR_ARCHITECTURE = 'AMD64'
$env:PROCESSOR_ARCHITEW6432 = ''
$asset = 'axoncode_1.2.3_windows_amd64.zip'
$zip = Join-Path $env:USERPROFILE $asset
Compress-Archive -LiteralPath (Join-Path $env:USERPROFILE axoncode.exe) -DestinationPath $zip
$hash = (Get-FileHash $zip).Hash
function Invoke-RestMethod {
    if ($simulateLimit) { throw '403 rate limit exceeded' }
    if ($args[1] -cne 'https://api.github.com/repos/Lzcwbcgs/AxonCode/releases/latest') { throw "unexpected API $args" }
    return @{tag_name='v1.2.3'}
}
function Invoke-WebRequest {
    param($Uri,$OutFile,[switch]$UseBasicParsing,$Method,$TimeoutSec)
    if ($Method -eq 'Head' -and $Uri -ceq 'https://github.com/Lzcwbcgs/AxonCode/releases/latest') {
        $target = [uri]'https://github.com/Lzcwbcgs/AxonCode/releases/tag/v1.2.3'
        if ($modern) { return @{BaseResponse=@{RequestMessage=@{RequestUri=$target}}} }
        return @{BaseResponse=@{ResponseUri=$target}}
    }
    $base = 'https://github.com/Lzcwbcgs/AxonCode/releases/download/v1.2.3'
    if ($Uri -ceq "$base/$asset") { Copy-Item $zip $OutFile }
    elseif ($Uri -ceq "$base/checksums.txt") { Set-Content $OutFile $manifest -Encoding ascii }
    else { throw "unexpected download $Uri" }
}
$script = [IO.File]::ReadAllText('scripts/install.ps1')
$script = $script.Replace("[Environment]::GetEnvironmentVariable('Path', 'User')", "'C:\existing'")
$script = $script.Replace("[Environment]::SetEnvironmentVariable('Path', `$newPath, 'User')", '$global:testPath = $newPath')
if ($script.Contains('[Environment]::')) { throw "unmocked environment access" }
$install = [scriptblock]::Create($script)
$manifest = "$hash  $asset"
& $install
$dir = Join-Path $env:USERPROFILE 'Programs\axoncode'
if ($global:testPath -ne "C:\existing;$dir" -or (Get-Command axoncode).Source -ne "$dir\axoncode.exe") { throw 'PATH failure' }
# Deny rename until the installer's first retry, without relying on timing.
$lock = [IO.File]::OpenRead("$dir\axoncode.exe")
$simulateLimit = $true
try {
    function Start-Sleep([int]$Milliseconds) {
        $lock.Dispose()
        Microsoft.PowerShell.Utility\Start-Sleep -Milliseconds $Milliseconds
    }
    & $install
    if ($lock.CanRead -or !(Test-Path "$dir\axoncode.exe.bak")) { throw 'locked upgrade not exercised' }
} finally {
    $lock.Dispose()
    Remove-Item Function:\Start-Sleep
}
Remove-Item -LiteralPath "$dir\axoncode.exe.path-added"
$modern = $true
foreach ($manifest in @("$hash  $asset.extra", ("0"*64+"  $asset"), "$hash  $asset`n$hash  $asset")) {
    try { & $install; throw "accepted invalid checksum" }
    catch { if ($_ -notmatch 'incorrect SHA256') { throw } }
}
& "$dir\axoncode.exe" uninstall
if ($LASTEXITCODE -ne 0 -or (Test-Path "$dir\axoncode.exe") -or !(Test-Path "$env:USERPROFILE\.axoncode\.upgrade_source")) { throw "uninstall failed" }
for ($n=0; $n -lt 50 -and (Get-ChildItem $dir -Filter '*.old'); $n++) { Start-Sleep -Milliseconds 100 }
if (Get-ChildItem $dir -Filter '*.old') { throw 'old image left behind' }
