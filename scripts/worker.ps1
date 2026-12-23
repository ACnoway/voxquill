param(
  [string]$Server = $env:VQ_SERVER,
  [string]$Root = $(if ($env:VQ_ROOT) { $env:VQ_ROOT } else { 'F:\tts' }),
  [string]$NodeName = $env:COMPUTERNAME
)
$ErrorActionPreference = 'Stop'
$exe = Join-Path $PSScriptRoot '..\bin\voxquill-worker.exe'
if (!(Test-Path $exe)) { throw 'Missing bin\voxquill-worker.exe' }
if (!$Server) { $Server = Read-Host 'Server URL (https://...)' }
$env:VQ_SERVER = $Server.TrimEnd('/')
$env:VQ_ROOT = (Resolve-Path $Root).Path
$env:VQ_NODE = $NodeName
$prompt = !$env:VQ_WORKER_TOKEN
try {
  if ($prompt) {
    $secret = Read-Host 'Worker token' -AsSecureString
    $env:VQ_WORKER_TOKEN = [System.Net.NetworkCredential]::new('', $secret).Password
  }
  & $exe
  if ($LASTEXITCODE -ne 0) { throw "Worker exited with code $LASTEXITCODE" }
} finally {
  if ($prompt) { Remove-Item Env:VQ_WORKER_TOKEN -ErrorAction SilentlyContinue }
}
