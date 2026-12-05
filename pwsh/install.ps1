$ErrorActionPreference = "Stop"

$BaseUrl = if ($env:CSUDK_BASE_URL) { $env:CSUDK_BASE_URL } else { "https://ssuu.us/csudk" }
$nonce = [guid]::NewGuid().ToString("N")
$InstallerUrl = "$BaseUrl/pwsh/common/install-main.ps1?r=$nonce"

$tempFile = Join-Path $env:TEMP ("csu-dk-install-" + [guid]::NewGuid().ToString("N") + ".ps1")
try {
    Invoke-WebRequest -Uri $InstallerUrl -OutFile $tempFile -UseBasicParsing
    & $tempFile
} finally {
    Remove-Item -LiteralPath $tempFile -Force -ErrorAction SilentlyContinue
}
