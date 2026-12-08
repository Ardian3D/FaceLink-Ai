param([switch]$Browser, [switch]$BuildServer)
$ErrorActionPreference = 'Stop'
$webRoot = Split-Path $PSScriptRoot -Parent
$repo = (git -C $webRoot rev-parse --show-toplevel).Trim()
if ($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath (Join-Path $repo 'backend/go.mod'))) {
    throw 'Run from the FaceLink worktree.'
}
$branch = (git -C $repo branch --show-current).Trim()
if ($branch -notin @('feat/facelink-live','codex/main-integration')) { throw 'Use an isolated FaceLink Live integration worktree.' }
$workspace = Join-Path $repo ('artifacts/live-test-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $workspace -Force | Out-Null
$pilot = 'tools/owner-operations/backend-source'
# The tracked pilot source is an overlay on the base module. Do not copy runtime
# directories, secrets, ignored databases, binaries, or local account state.
foreach ($source in @('backend',$pilot)) {
    $files = git -C $repo -c core.quotePath=false ls-files -- $source
    if ($LASTEXITCODE -ne 0) { throw 'Cannot enumerate source files.' }
    foreach ($file in $files) {
        $relative = $file.Substring($source.Length + 1)
        $outFile = Join-Path $workspace $relative
        New-Item -ItemType Directory -Force -Path (Split-Path $outFile -Parent) | Out-Null
        Copy-Item -LiteralPath (Join-Path $repo $file) -Destination $outFile
    }
}
$priorBrowser = $env:FACELINK_LIVE_BROWSER
Push-Location $workspace
try {
    if ($Browser) { $env:FACELINK_LIVE_BROWSER = $webRoot }
    else { $env:FACELINK_LIVE_BROWSER = $null }
    go test -count=1 ./internal/livetelemetry ./internal/httpapi -run 'Test(BoundedReplayAndPrivacy|Live|EmailOTP)' -v
    if ($LASTEXITCODE -ne 0) { throw 'Focused Go tests failed.' }
    go test -count=1 ./internal/emailotp ./internal/smtpemail
    if ($LASTEXITCODE -ne 0) { throw 'Existing OTP service tests failed.' }
    if ($BuildServer) {
        go build -trimpath -buildvcs=false -o (Join-Path $workspace 'facelink-live-test.exe') ./cmd/pilot-staging-serve
        if ($LASTEXITCODE -ne 0) { throw 'Candidate Go build failed.' }
    }
} finally {
    $env:FACELINK_LIVE_BROWSER = $priorBrowser
    Pop-Location
}
Write-Output "Isolated build and test source: $workspace"
