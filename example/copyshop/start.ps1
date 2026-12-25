param([switch]$Stop)
$ErrorActionPreference = 'Stop'
$root = (Get-Item $PSScriptRoot).Parent.Parent.FullName
$base = Join-Path $root '.local-dual'
$script = Join-Path $PSScriptRoot 'server.py'
$pidFile = Join-Path $base 'copyshop.pid'
if (Test-Path $pidFile) {
    $serverId = [int](Get-Content $pidFile -Raw)
    $instance = Get-CimInstance Win32_Process -Filter "ProcessId=$serverId"
    if ($instance -and $instance.Name -eq 'python.exe' -and $instance.CommandLine.Contains($script)) {
        if (!$Stop) { Write-Host "Already running http://127.0.0.1:18182/"; return }
        Stop-Process -Id $serverId
    }
}
if ($Stop) { return }
python -X utf8 "$PSScriptRoot/setup_demo.py"
if ($LASTEXITCODE) { throw "Local application configuration failed." }
$server = Start-Process -FilePath (Get-Command python).Source -ArgumentList @('-X','utf8',('"' + $script + '"')) -WindowStyle Hidden -WorkingDirectory $PSScriptRoot -PassThru -RedirectStandardOutput "$base/copyshop.log" -RedirectStandardError "$base/copyshop.err"
$server.Id | Set-Content -Encoding ASCII $pidFile
for ($i=0; $i -lt 30 -and !$server.HasExited; $i++) {
    Start-Sleep -Milliseconds 250
    try {
        $health=Invoke-RestMethod -Uri 'http://127.0.0.1:18182/health' -TimeoutSec 2
        if ($health.service -eq 'copyshop' -and !$server.HasExited) {
            Write-Host "Copyshop http://127.0.0.1:18182/ PID $($server.Id)"
            return
        }
    } catch { continue }
}
throw "Check $base/copyshop.err"
