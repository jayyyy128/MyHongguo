# MyHongguo 构建脚本
#   .\build.ps1              只编译单文件 exe（默认，最快）
#   .\build.ps1 -Package     额外用 mygo 打 windows/amd64 安装包
#   .\build.ps1 -Run         编译完顺手启动
param(
    [switch]$Package,
    [switch]$Run
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $root

# 若系统 PATH 未包含 Go，优先检查环境变量 GO_BIN 或 %USERPROFILE%\sdk\go\bin
if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    $candidates = @($env:GO_BIN, (Join-Path $env:USERPROFILE "sdk\go\bin")) | Where-Object { $_ }
    foreach ($dir in $candidates) {
        if (Test-Path (Join-Path $dir "go.exe")) {
            $env:Path = "$dir;$env:Path"
            break
        }
    }
}
if (-not $env:GOPROXY) { $env:GOPROXY = "https://goproxy.cn,direct" }

Write-Host "== gofmt ==" -ForegroundColor Cyan
$unformatted = & gofmt -l internal\app cmd main.go
if ($unformatted) {
    & gofmt -w internal\app cmd main.go
    Write-Host "  formatted: $($unformatted -join ', ')"
} else {
    Write-Host "  clean"
}

Write-Host "== build ==" -ForegroundColor Cyan
# 正在跑的 exe 占着文件，复制会失败，先关掉
$running = Get-Process MyHongguo -ErrorAction SilentlyContinue
if ($running) {
    Write-Host "  stopping running MyHongguo ($($running.Id -join ','))"
    $running | Stop-Process -Force
    Start-Sleep -Seconds 1
}
# 图标走 mygo：它会把 icon.png 转成 mygo_windows_amd64.syso（图标 + manifest + 版本信息）
# 再编译，普通的 go build 拿不到 .syso，exe 就会退回到默认图标。
& go tool mygo build -platform windows/amd64
if ($LASTEXITCODE -ne 0) { throw "mygo build failed" }
$built = Join-Path $root "build.noindex\windows-amd64\MyHongguo.exe"
if (Test-Path $built) {
    Copy-Item $built (Join-Path $root "MyHongguo.exe") -Force
} else {
    throw "mygo build produced no exe at $built"
}
$exe = Get-Item MyHongguo.exe
Write-Host ("  {0}  {1:N1} MB  {2}" -f $exe.Name, ($exe.Length / 1MB), $exe.LastWriteTime)

if ($Package) {
    Write-Host "== mygo package ==" -ForegroundColor Cyan
    & go tool mygo build -platform windows/amd64
    if ($LASTEXITCODE -ne 0) { throw "mygo build failed" }
}

if ($Run) {
    Write-Host "== run ==" -ForegroundColor Cyan
    Start-Process -FilePath (Join-Path $root "MyHongguo.exe") -WorkingDirectory $root
}

Write-Host "done" -ForegroundColor Green