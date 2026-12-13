# Publish live-service/source.json without building or repackaging modules.
$ErrorActionPreference = 'Stop'
$repo = 'Fifth-Ace/routerforge'
$root = Split-Path -Parent $PSScriptRoot
$key = Join-Path $env:LOCALAPPDATA 'RouterForge\Signing\live-service.ed25519'
$commit = ''; $runId = ''
function Run([string]$exe, [string[]]$arguments) {
    $old = $ErrorActionPreference; $ErrorActionPreference = 'Continue'
    try { & $exe @arguments; $rc = $LASTEXITCODE }
    finally { $ErrorActionPreference = $old }
    if ($rc -ne 0) { throw "COMMAND_FAIL rc=$rc : $exe $($arguments -join ' ')" }
}
Push-Location -LiteralPath $root
try {
    Write-Host '=== PRECHECK / LIVE SERVICE PUBLICATION ==='
    $paths = @('live-service/source.json','live-service/feed.json')
    $dirty = @(Run 'git' @('diff','HEAD','--name-only'))
    if (@($dirty | Where-Object { $_ -notin $paths }).Count -ne 0) { throw 'UNRELATED_TRACKED_CHANGES' }
    $head = Run 'git' @('rev-parse','HEAD')
    $remote = Run 'git' @('ls-remote','origin','refs/heads/dev')
    if ($remote -notmatch ('^'+$head+'\s+refs/heads/dev$')) { throw 'DEV_BASE_MISMATCH' }
    if (-not (Test-Path -LiteralPath $key -PathType Leaf)) { throw 'SIGNING_KEY_NOT_FOUND' }
    Write-Host '=== ACTION / SIGN FEED ==='
    $oldModule = $env:GO111MODULE; $oldToolchain = $env:GOTOOLCHAIN
    try {
        $env:GO111MODULE = 'off'; $env:GOTOOLCHAIN = 'local'
        Run 'go.exe' @('run','scripts/live-service-publisher.go','publish','-key',$key)
        Run 'go.exe' @('test','./internal/liveservice','-run','^TestPublishedFeed$','-count=1')
    } finally { $env:GO111MODULE=$oldModule; $env:GOTOOLCHAIN=$oldToolchain }
    Run 'git' (@('add','--') + $paths)
    Run 'git' @('commit','-m','chore(live-service): publish signed service feed [rf-ci-only]')
    $commit = Run 'git' @('rev-parse','HEAD')
    Run 'git' @('push','origin','HEAD:refs/heads/dev')
    Write-Host '=== LIVE / CI ==='
    for ($i=0; $i -lt 90; $i++) {
        $runId = Run 'gh' @('run','list','--repo',$repo,'--workflow','ci.yml','--branch','dev','--event','push','--commit',$commit,'--limit','1','--json','databaseId','--jq','.[0].databaseId')
        if ($runId) { break }; Start-Sleep -Seconds 3
    }
    if (-not $runId) { throw 'CI_NOT_FOUND' }
    Write-Host "CI_RUN_ID: $runId"
    try { Run 'gh' @('run','watch',$runId,'--repo',$repo,'--exit-status') }
    catch { & gh run view $runId --repo $repo --log-failed; throw }
    Write-Host '=== RESULT ==='
    Write-Host 'STATE: PASS / LIVE SERVICE FEED PUBLISHED'
    Write-Host "COMMIT: $commit"
    Write-Host "CI_RUN_ID: $runId"
    Write-Host 'IPK BUILD: NOT REQUESTED / CI-ONLY'
    Write-Host 'FEED: https://raw.githubusercontent.com/Fifth-Ace/routerforge/dev/live-service/feed.json'
} catch { Write-Host "COMMIT: $commit"; Write-Host "CI_RUN_ID: $runId"; throw }
finally { Pop-Location }
