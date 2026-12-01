#Requires -Version 5.1
<#
.SYNOPSIS
  Start/stop local testdb Postgres and run testdb / integration commands.

.DESCRIPTION
  Sets YEETCRAFT_TEST_MODE and TEST_DATABASE_URL (see testdb-env.ps1) only while
  the script runs. The caller's previous values and working directory are
  restored when it exits, even on failure.

.EXAMPLE
  .\scripts\testdb.ps1 up
  .\scripts\testdb.ps1 prepare
  .\scripts\testdb.ps1 integration
#>
[CmdletBinding()]
param(
    [Parameter(Position = 0)]
    [ValidateSet('up', 'down', 'destroy', 'logs', 'prepare', 'seed', 'reset', 'verify', 'integration', 'env')]
    [string]$Command = 'up'
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$RepoRoot = Split-Path -Parent $PSScriptRoot
$ManagedEnvNames = @('YEETCRAFT_TEST_MODE', 'TEST_DATABASE_URL')
$PreviousEnv = @{}
foreach ($name in $ManagedEnvNames) {
    $PreviousEnv[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}

function Invoke-Compose {
    param([Parameter(Mandatory = $true)][string[]]$ComposeArgs)
    $dockerArgs = @('compose') + $ComposeArgs
    & docker @dockerArgs
    if ($LASTEXITCODE -ne 0) {
        throw "docker compose failed with exit code $LASTEXITCODE"
    }
}

function Invoke-Testdb {
    param([Parameter(Mandatory = $true)][string]$Subcommand)
    Push-Location (Join-Path $RepoRoot 'backend')
    try {
        & go run ./cmd/testdb $Subcommand
        if ($LASTEXITCODE -ne 0) {
            throw "testdb $Subcommand failed with exit code $LASTEXITCODE"
        }
    }
    finally {
        Pop-Location
    }
}

Push-Location $RepoRoot
try {
    . (Join-Path $PSScriptRoot 'testdb-env.ps1')

    switch ($Command) {
        'up' {
            Invoke-Compose -ComposeArgs @('up', '-d', '--wait')
            Write-Host "testdb listening at $env:TEST_DATABASE_URL"
        }
        'down' { Invoke-Compose -ComposeArgs @('down') }
        'destroy' { Invoke-Compose -ComposeArgs @('down', '-v') }
        'logs' {
            $dockerArgs = @('compose', 'logs', '-f', 'testdb')
            & docker @dockerArgs
        }
        'prepare' {
            Invoke-Compose -ComposeArgs @('up', '-d', '--wait')
            Invoke-Testdb prepare
        }
        'seed' { Invoke-Testdb seed }
        'reset' { Invoke-Testdb reset }
        'verify' { Invoke-Testdb verify }
        'integration' {
            Invoke-Compose -ComposeArgs @('up', '-d', '--wait')
            Push-Location (Join-Path $RepoRoot 'backend')
            try {
                # Same as the CI Integration job: every integration-tagged package,
                # one package at a time because they share one database.
                & go test -tags=integration -p 1 ./...
                if ($LASTEXITCODE -ne 0) {
                    throw "integration tests failed with exit code $LASTEXITCODE"
                }
            }
            finally {
                Pop-Location
            }
        }
        'env' {
            Write-Host "YEETCRAFT_TEST_MODE=$($env:YEETCRAFT_TEST_MODE)"
            Write-Host "TEST_DATABASE_URL=$($env:TEST_DATABASE_URL)"
            Write-Host 'This script sets these only while it runs and restores your shell''s values on exit.'
            Write-Host 'To keep them in the current shell (for example for Playwright), dot-source:'
            Write-Host '  . .\scripts\testdb-env.ps1'
            Write-Host '  $env:API_KEY = ''e2e-test-token-not-a-secret-00000000'''
            Write-Host '  $env:E2E_WRITE_TOKEN = ''e2e-test-token-not-a-secret-00000000'''
        }
    }
}
finally {
    foreach ($name in $ManagedEnvNames) {
        [Environment]::SetEnvironmentVariable($name, $PreviousEnv[$name], 'Process')
    }
    Pop-Location
}
