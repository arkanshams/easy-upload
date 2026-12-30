# Builds the interface and the Linux programs into .\release. Needs Node.js 22+ and Go 1.27+.
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
function Invoke-Step([scriptblock]$Step) { & $Step; if ($LASTEXITCODE) { throw "Failed: $Step" } }

Push-Location web
if (-not (Test-Path node_modules)) { Invoke-Step { npm ci } }
Invoke-Step { npm run build }
Pop-Location

New-Item -ItemType Directory -Force release | Out-Null
Push-Location server
try {
    Invoke-Step { go test . }
    $env:CGO_ENABLED = '0'; $env:GOOS = 'linux'
    foreach ($arch in 'amd64', 'arm64') {
        $env:GOARCH = $arch
        Invoke-Step { go build -trimpath -ldflags '-s -w' -o "../release/barandaz-linux-$arch" . }
        Invoke-Step { go test -c -trimpath -ldflags '-s -w' -o "../release/selftest-linux-$arch" . }
    }
} finally {
    Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue
    Pop-Location
}
Copy-Item deploy\* release\ -Force
Write-Host 'Ready in .\release'
