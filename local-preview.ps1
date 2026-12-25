# Local development only. This script never connects to a configured production database.
param([ValidateSet("both","gateway","points","db")][string]$Service="both",[switch]$Stop)
$ErrorActionPreference="Stop"
$OutputEncoding=[System.Text.UTF8Encoding]::new($false)
$base=Join-Path $PSScriptRoot ".local-dual"
$container="metergate-pointdesk-local"
$port=55548
$gateway=$Service -in "both","gateway"
$points=$Service -in "both","points"
function Stop-PreviewBinary($name) {
    $file=Join-Path $base "$name.exe"
    Get-Process -Name $name -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $file } | ForEach-Object {
        Stop-Process -InputObject $_
        $_.WaitForExit(5000) | Out-Null
    }
}
if ($Stop) {
    if ($points) { Stop-PreviewBinary "pointdesk" }
    if ($gateway) { Stop-PreviewBinary "metergate" }
    return
}
function New-PreviewSecret {
    $b=New-Object byte[] 32
    $rng=[Security.Cryptography.RandomNumberGenerator]::Create()
    $rng.GetBytes($b)
    $rng.Dispose()
    [Convert]::ToBase64String($b)
}
function Invoke-PreviewSql($db,$user,$sql) {
    $sql | docker exec -i $container psql -X -q -t -A -v ON_ERROR_STOP=1 -U $user -d $db
    if ($LASTEXITCODE) { throw "SQL initialization failed for $db" }
}
function Start-PreviewBinary($name,$addr,$path) {
    Start-Process -WindowStyle Hidden -WorkingDirectory $path -FilePath (Join-Path $base "$name.exe") -RedirectStandardError "$base/$name.err" -RedirectStandardOutput "$base/$name.log" -PassThru | ForEach-Object {
        for ($i=0;$i -lt 40 -and !$_.HasExited;$i++) {
            Start-Sleep -Milliseconds 300
            try {
                $status=Invoke-WebRequest -UseBasicParsing "http://$addr/health" -TimeoutSec 2
                if ($status.StatusCode -eq 200 -and !$_.HasExited) { Write-Host "$name http://$addr/ PID $($_.Id)"; return }
            } catch { continue }
        }
        throw "Could not start $name. See $base/$name.err"
    }
}
New-Item -ItemType Directory -Force -Path "$base/meter","$base/point" | Out-Null
$file="$base/credentials.json"
if (!(Test-Path $file)) {
    $secrets=@{master=New-PreviewSecret}
    foreach ($k in "postgres","meter","point","gatewayAdmin","pointsAdmin","call") {
        $secrets[$k]=(New-PreviewSecret).Replace("+","-").Replace("/","_").TrimEnd("=")
    }
    $secrets | ConvertTo-Json | Set-Content -Encoding UTF8 $file
}
$cred=Get-Content -Raw $file | ConvertFrom-Json
$owner=docker ps -a --filter "name=^/$container$" --format '{{.Labels}}'
if ($LASTEXITCODE) {throw "Docker is unavailable"}
if ($null -eq $owner) {
    $env:POSTGRES_PASSWORD=$cred.postgres
    docker run -d --name $container --label pointdesk.preview=dual -p "127.0.0.1:$($port):5432" -v pointdesk-dev-data:/var/lib/postgresql -e POSTGRES_PASSWORD postgres:18 | Out-Null
    $env:POSTGRES_PASSWORD=$null
} elseif ($owner -match "pointdesk.preview=dual") {
    docker start $container | Out-Null
} else { throw "Container name in use" }
if ($LASTEXITCODE) { throw "Cannot start preview database" }
for ($i=0;$i -lt 60;$i++) {
    docker exec $container pg_isready -h 127.0.0.1 -U postgres -q
    if (!$LASTEXITCODE) {break}
    Start-Sleep -Milliseconds 500
}
foreach ($n in "meter","point") {
    if (!(Invoke-PreviewSql postgres postgres "select 1 from pg_database where datname='$($n)_demo'")) {
        Invoke-PreviewSql postgres postgres "create role $n login password '$($cred.$n)'; create database $($n)_demo owner $n; revoke connect on database $($n)_demo from public; grant connect on database $($n)_demo to $n;"
    }
}
if ($Service -eq "db") {return}
if ($gateway) {
    if (!(Invoke-PreviewSql meter_demo meter "select to_regclass('public.requests')")) {
        Invoke-PreviewSql meter_demo meter (Get-Content -Raw -Encoding UTF8 "$PSScriptRoot/gateway/db/001.sql")
    }
    if (!(Invoke-PreviewSql meter_demo meter "select to_regclass('public.daily_budget')")) {
        Invoke-PreviewSql meter_demo meter (Get-Content -Raw -Encoding UTF8 "$PSScriptRoot/gateway/db/002-text-nodes.sql")
    }
    $env:MG_TEXT_NODE=$null
    if (!(Test-Path "$base/meter/config.json")) { Copy-Item "$PSScriptRoot/gateway/config.example.json" "$base/meter/config.json" }
    Push-Location "$PSScriptRoot/gateway"
    try {
        if (!(Test-Path "frontend/dist/index.html")) {
            npm run build --prefix frontend
            if ($LASTEXITCODE) {throw "Please install web dependencies first"}
        }
        Stop-PreviewBinary "metergate"
        go build -tags nomsgpack,console,previewmodel -o "$base/metergate.exe" ./backend
        if ($LASTEXITCODE) {throw "Gateway build failed"}
    } finally { Pop-Location }
    $env:MG_ADMIN_USER="admin"
    $env:MG_ADMIN_PASSWORD=$cred.gatewayAdmin
    $env:MG_MASTER_KEY=$cred.master
    $env:MG_CALL=$cred.call
    $env:MG_LISTEN="127.0.0.1:18180"
    $env:DATABASE_URL="postgres://meter:$($cred.meter)@127.0.0.1:$port/meter_demo?sslmode=disable"
    $env:MG_UPSTREAM=$null
    $env:MG_AUDIO=$null
    Get-ChildItem Env:MG_PROVIDER_* | ForEach-Object { [Environment]::SetEnvironmentVariable($_.Name,$null,"Process") }
    Start-PreviewBinary metergate $env:MG_LISTEN "$base/meter"
    $env:MG_ADMIN_PASSWORD=$env:MG_MASTER_KEY=$env:MG_CALL=$env:DATABASE_URL=$null
}
if ($points) {
    Push-Location "$PSScriptRoot/points"
    try {
        Stop-PreviewBinary "pointdesk"
        go build -o "$base/pointdesk.exe" ./backend
        if ($LASTEXITCODE) {throw "PointDesk build failed"}
    } finally { Pop-Location }
    $env:POINTS_ADMIN_PASSWORD=$cred.pointsAdmin
    $env:POINTS_LISTEN="127.0.0.1:18181"
    $env:POINTS_DATABASE_URL="postgres://point:$($cred.point)@127.0.0.1:$port/point_demo?sslmode=disable"
    Start-PreviewBinary pointdesk $env:POINTS_LISTEN "$base/point"
    $env:POINTS_ADMIN_PASSWORD=$env:POINTS_DATABASE_URL=$null
}
