param(
  [string]$Server = $env:VQ_SERVER,
  [string]$Root = $env:VQ_ROOT,
  [string]$NodeName = $env:COMPUTERNAME
)
$ErrorActionPreference = 'Stop'
$exe = Join-Path $PSScriptRoot '..\voxquill-worker.exe'
if (!(Test-Path $exe)) { $exe = Join-Path $PSScriptRoot '..\bin\voxquill-worker.exe' }
if (!(Test-Path $exe)) { throw 'Missing voxquill-worker.exe' }
if (!$Server) { $Server = Read-Host 'Server URL (https://...)' }
$env:VQ_SERVER = $Server.TrimEnd('/')
if (!$Root) {
  $Root = Join-Path $PSScriptRoot '..'
  if (!(Test-Path -LiteralPath (Join-Path $Root 'envs')) -and (Test-Path -LiteralPath 'F:\tts\envs')) {
    $Root = 'F:\tts' # Legacy layout
  }
}
$env:VQ_ROOT = (Resolve-Path -LiteralPath $Root).Path
$env:VQ_NODE = $NodeName
$prompt = !$env:VQ_WORKER_TOKEN
try {
  if ($prompt) {
    $secret = Read-Host 'Worker token' -AsSecureString
    $env:VQ_WORKER_TOKEN = [System.Net.NetworkCredential]::new('', $secret).Password
  }
  & $exe --cli
  if ($LASTEXITCODE -ne 0) { throw "Worker exited with code $LASTEXITCODE" }
} finally {
  if ($prompt) { Remove-Item Env:VQ_WORKER_TOKEN -ErrorAction SilentlyContinue }
}
