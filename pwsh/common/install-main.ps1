$ErrorActionPreference = "Stop"

$BaseUrl = if ($env:CSUDK_BASE_URL) { $env:CSUDK_BASE_URL } else { "https://ssuu.us/csudk" }
$DlBase = if ($env:CSUDK_DL_BASE) { $env:CSUDK_DL_BASE } else { "https://dl.barkure.cn/csu-dk" }
$HomeDir = $HOME
$BinDir = Join-Path $HomeDir ".local\bin"
$ConfigDir = Join-Path $HomeDir ".config\csu-dk"
$DataDir = Join-Path $HomeDir ".local\share\csu-dk"
$BinPath = Join-Path $BinDir "csu-dk.exe"
$RunnerPath = Join-Path $BinDir "csu-dk-run.ps1"
$ConfigPath = Join-Path $ConfigDir "config.ps1"
$LogFile = Join-Path $DataDir "csu-dk.log"
$TaskName = "csu-dk"

$USERNAME = ""
$PASSWORD = ""
$RUN_TIME = "20:05"

if (Test-Path -LiteralPath $ConfigPath) {
    . $ConfigPath
}

function Prompt-WithDefault {
    param([string]$Prompt, [string]$DefaultValue)
    if ([string]::IsNullOrEmpty($DefaultValue)) {
        return Read-Host $Prompt
    }
    $val = Read-Host "$Prompt [$DefaultValue]"
    if ([string]::IsNullOrEmpty($val)) { return $DefaultValue }
    return $val
}

function Prompt-Password {
    param([string]$DefaultValue)
    $label = if ([string]::IsNullOrEmpty($DefaultValue)) { "密码" } else { "密码（留空保持不变）" }
    $plain = Read-Host $label
    if ([string]::IsNullOrEmpty($plain)) { return $DefaultValue }
    return $plain
}

function Escape-PsSingleQuoted {
    param([string]$Value)
    return "'" + ($Value -replace "'", "''") + "'"
}

function Get-AssetName {
    $arch = if ($env:PROCESSOR_ARCHITECTURE) { $env:PROCESSOR_ARCHITECTURE } else { "AMD64" }
    switch ($arch) {
        "AMD64" { return "csu-dk-windows-amd64.exe" }
        "ARM64" { return "csu-dk-windows-amd64.exe" }
        "x86"   { return "csu-dk-windows-386.exe" }
        default { throw "Unsupported processor architecture: $arch" }
    }
}

function Collect-Config {
    while ($true) {
        $script:USERNAME = (Prompt-WithDefault "学号" $script:USERNAME).Trim()
        if (-not [string]::IsNullOrEmpty($script:USERNAME)) { break }
        Write-Warning "学号不能为空。"
    }
    while ($true) {
        $script:PASSWORD = Prompt-Password $script:PASSWORD
        if (-not [string]::IsNullOrEmpty($script:PASSWORD)) { break }
        Write-Warning "密码不能为空。"
    }
    while ($true) {
        $script:RUN_TIME = (Prompt-WithDefault "每日打卡时间 (HH:MM)" $script:RUN_TIME).Trim()
        if ($script:RUN_TIME -match '^([01][0-9]|2[0-3]):[0-5][0-9]$') { break }
        Write-Warning "时间格式无效，请输入 24 小时制 HH:MM（例如 20:05）。"
        $script:RUN_TIME = "20:05"
    }
}

function Install-Binary {
    $asset = Get-AssetName
    $tempBin = Join-Path $env:TEMP ("csu-dk-" + [guid]::NewGuid().ToString("N") + ".exe")
    try {
        Write-Host "Downloading $asset..."
        Invoke-WebRequest -Uri "$DlBase/$asset" -OutFile $tempBin -UseBasicParsing
        New-Item -ItemType Directory -Path $BinDir, $ConfigDir, $DataDir -Force | Out-Null
        Move-Item -LiteralPath $tempBin -Destination $BinPath -Force
    } finally {
        Remove-Item -LiteralPath $tempBin -Force -ErrorAction SilentlyContinue
    }
}

function Write-ConfigAndRunner {
    $utf8Bom = New-Object System.Text.UTF8Encoding($true)
    $configContent = @(
        '$USERNAME = ' + (Escape-PsSingleQuoted $USERNAME)
        '$PASSWORD = ' + (Escape-PsSingleQuoted $PASSWORD)
        '$RUN_TIME = ' + (Escape-PsSingleQuoted $RUN_TIME)
    ) -join "`r`n"
    [System.IO.File]::WriteAllText($ConfigPath, $configContent + "`r`n", $utf8Bom)

    $runnerContent = @'
$ErrorActionPreference = "Continue"
$HomeDir = $HOME
$ConfigPath = Join-Path $HomeDir ".config\csu-dk\config.ps1"
$LogFile = Join-Path $HomeDir ".local\share\csu-dk\csu-dk.log"
$BinPath = Join-Path $HomeDir ".local\bin\csu-dk.exe"

if (-not (Test-Path -LiteralPath $ConfigPath)) {
    throw "Config not found: $ConfigPath"
}
. $ConfigPath

$logDir = Split-Path -Parent $LogFile
New-Item -ItemType Directory -Path $logDir -Force | Out-Null
$stamp = Get-Date -Format "yyyy-MM-dd HH:mm:ss"
Add-Content -LiteralPath $LogFile -Value "=== $stamp ===" -Encoding UTF8
& $BinPath -u $USERNAME -p $PASSWORD 2>&1 | ForEach-Object { [string]$_ } | Add-Content -LiteralPath $LogFile -Encoding UTF8
'@
    [System.IO.File]::WriteAllText($RunnerPath, $runnerContent + "`r`n", $utf8Bom)
}

function Register-DailyTask {
    $baseTime = [datetime]::ParseExact($RUN_TIME, "HH:mm", [Globalization.CultureInfo]::InvariantCulture)
    $retryTime = $baseTime.AddMinutes(30)

    $powershellExe = Join-Path $env:SystemRoot "System32\WindowsPowerShell\v1.0\powershell.exe"
    $action = New-ScheduledTaskAction -Execute $powershellExe -Argument "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$RunnerPath`""
    $triggers = @(
        (New-ScheduledTaskTrigger -Daily -At $baseTime.ToString("HH:mm")),
        (New-ScheduledTaskTrigger -Daily -At $retryTime.ToString("HH:mm"))
    )
    $settings = New-ScheduledTaskSettingsSet -StartWhenAvailable -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries

    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false -ErrorAction SilentlyContinue
    Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger $triggers -Settings $settings -Description "csu-dk daily task" | Out-Null
    Write-Host "Registered scheduled task: $TaskName (daily at $($baseTime.ToString('HH:mm')) and $($retryTime.ToString('HH:mm')))"
}

Collect-Config
Install-Binary
Write-ConfigAndRunner
Register-DailyTask

Write-Host "Verifying credentials..."
& $BinPath -u $USERNAME -p $PASSWORD --status
if ($LASTEXITCODE -eq 0 -or $LASTEXITCODE -eq 2) {
    Write-Host "账号验证成功！安装完成，将于每日 $RUN_TIME 自动打卡。"
} else {
    Write-Warning "账号验证失败（退出码 $LASTEXITCODE），请检查学号密码或网络后重新执行安装命令。"
}

Write-Host "Installed binary: $BinPath"
Write-Host "Installed config: $ConfigPath"
Write-Host "Log file: $LogFile"
