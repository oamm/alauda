[CmdletBinding()]
param(
    [string]$Address = "127.0.0.1",
    [int]$Port = 9700,
    [string]$StoragePath,
    [Alias("Database")]
    [string]$DatabaseProvider = $(if ($env:ALAUDA_STORAGE_PROVIDER) { $env:ALAUDA_STORAGE_PROVIDER } else { "sqlite" }),
    [switch]$SkipUiBuild,
    [switch]$OpenBrowser,
    [switch]$ResetDevPassword,
    [switch]$EnableAgents,
    [string]$AgentCoreUrl,
    [string]$TlsCert,
    [string]$TlsKey
)

$ErrorActionPreference = "Stop"

$agentEnvironment = @{}
if ($EnableAgents) {
    $coreUri = $null
    if ($AgentCoreUrl -cnotmatch '^https://[^/?#@\\]+/?$' -or
        -not [Uri]::TryCreate($AgentCoreUrl, [UriKind]::Absolute, [ref]$coreUri)) {
        throw "-EnableAgents requires -AgentCoreUrl with the HTTPS origin that agents will reach, without a path, query, or credentials."
    }
    if (-not $TlsCert -or -not $TlsKey) {
        throw "-EnableAgents requires -TlsCert and -TlsKey. Supply PEM files for a certificate trusted by browsers and agent hosts."
    }
    $certificateFile = Get-Item -LiteralPath $TlsCert -ErrorAction SilentlyContinue
    $privateKeyFile = Get-Item -LiteralPath $TlsKey -ErrorAction SilentlyContinue
    if ($certificateFile -isnot [System.IO.FileInfo] -or $privateKeyFile -isnot [System.IO.FileInfo]) {
        throw "-TlsCert and -TlsKey must point to existing PEM files."
    }

    $agentEnvironment = @{
        REGISTRY_AGENTS_ENABLED = "true"
        REGISTRY_AGENTS_CORE_URL = $coreUri.GetLeftPart([UriPartial]::Authority)
        REGISTRY_TLS_CERT = $certificateFile.FullName
        REGISTRY_TLS_KEY = $privateKeyFile.FullName
    }
} elseif ($AgentCoreUrl -or $TlsCert -or $TlsKey) {
    throw "Use -EnableAgents with -AgentCoreUrl, -TlsCert, and -TlsKey."
}

$repoRoot = Resolve-Path (Join-Path $PSScriptRoot "..")
Set-Location $repoRoot

$DatabaseProvider = $DatabaseProvider.ToLowerInvariant()
if ($DatabaseProvider -eq "postgresql") { $DatabaseProvider = "postgres" }
if ($DatabaseProvider -notin @("postgres", "sqlite")) { throw "Unsupported database provider '$DatabaseProvider'. Supported values: postgres, sqlite." }

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    throw "Go is not available on PATH. Install Go 1.21+ or add it to PATH, then run this script again."
}

function Get-DevPostgresPassword {
    if ($env:ALAUDA_DEV_POSTGRES_PASSWORD) { return $env:ALAUDA_DEV_POSTGRES_PASSWORD }

    if ((Test-Path -LiteralPath ".env") -or $env:COMPOSE_ENV_FILES) {
        # Compose owns dotenv quoting, interpolation and precedence. Project only the
        # one requested value, without rendering the stack or contacting the daemon.
        $model = 'services: {}' + "`n" + 'x-password: "${ALAUDA_DEV_POSTGRES_PASSWORD:-}"'
        $resolved = $model | docker compose -f - config --format json
        if ($LASTEXITCODE -ne 0) { throw "Could not read the development Compose environment." }
        $value = ($resolved -join "`n" | ConvertFrom-Json).'x-password'
        if ($value) {
            # Compose escapes literal dollar signs when serializing a reusable model.
            return $value.Replace('$$', '$')
        }
    }

    if ([Console]::IsInputRedirected) {
        throw "Set ALAUDA_DEV_POSTGRES_PASSWORD in the process environment or the repository .env file before starting PostgreSQL non-interactively."
    }
    $credential = Read-Host "Development PostgreSQL password (use the current registry role password for an existing volume)" -AsSecureString
    try {
        if (!$credential -or $credential.Length -eq 0) { throw "A development PostgreSQL password is required." }
        return [System.Net.NetworkCredential]::new('', $credential).Password
    } finally {
        if ($credential) { $credential.Dispose() }
    }
}

if (!$StoragePath) {
    $StoragePath = if ($DatabaseProvider -eq "sqlite") { ".artifacts/alauda-dev.db" } else { ".artifacts/dev-registry.db" }
}
$StoragePath = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($StoragePath)
Write-Host "Storage provider: $DatabaseProvider"

if ($DatabaseProvider -eq "postgres" -and $env:ALAUDA_DATABASE_URL) {
    $databaseUrl = $env:ALAUDA_DATABASE_URL
} elseif ($DatabaseProvider -eq "postgres") {
    if (-not (Get-Command docker -ErrorAction SilentlyContinue)) { throw "Docker is required for PostgreSQL development. Set ALAUDA_DATABASE_URL for external PostgreSQL, or use -Database SQLite." }
    docker compose version | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "Docker Compose is unavailable. Install the Docker Compose plugin or use -DatabaseProvider sqlite." }
    $dockerEndpoint = docker context inspect --format '{{.Endpoints.docker.Host}}'
    if ($LASTEXITCODE -ne 0 -or -not $dockerEndpoint) { throw "Could not determine the active Docker context endpoint." }
    $postgresHost = $env:ALAUDA_POSTGRES_HOST
    if (-not $postgresHost) {
        $postgresHost = "localhost"
        if ($dockerEndpoint -match '^(tcp|ssh|http|https)://') {
            $postgresHost = ([uri]$dockerEndpoint.Trim()).Host
        }
    }
    $postgresPort = $env:ALAUDA_POSTGRES_PORT
    if (-not $postgresPort) {
        $postgresPort = if ($dockerEndpoint -match '^(tcp|ssh|http|https)://') { "5433" } else { "5432" }
        if ($postgresHost -in @("localhost", "127.0.0.1", "::1")) {
            $probe = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, 5432)
            try { $probe.Start() } catch { $postgresPort = "5433" } finally { $probe.Stop() }
        }
    }
    $postgresPassword = Get-DevPostgresPassword
    $previousDevPassword = $env:ALAUDA_DEV_POSTGRES_PASSWORD
    $previousPostgresPort = $env:ALAUDA_POSTGRES_PORT
    try {
        $env:ALAUDA_POSTGRES_PORT = $postgresPort
        $env:ALAUDA_DEV_POSTGRES_PASSWORD = $postgresPassword
        docker compose -f docker-compose.yml -f docker-compose.postgres.yml up -d --wait --wait-timeout 60 postgres
        if ($LASTEXITCODE -ne 0) { throw "Docker Compose failed to start PostgreSQL (exit code $LASTEXITCODE)." }
    } finally {
        $env:ALAUDA_DEV_POSTGRES_PASSWORD = $previousDevPassword
        $env:ALAUDA_POSTGRES_PORT = $previousPostgresPort
    }
    $hostDatabaseReady = $false
    for ($attempt = 0; $attempt -lt 20; $attempt++) {
        $client = [System.Net.Sockets.TcpClient]::new()
        try {
            $connect = $client.BeginConnect($postgresHost, [int]$postgresPort, $null, $null)
            if ($connect.AsyncWaitHandle.WaitOne(500) -and $client.Connected) {
                $client.EndConnect($connect)
                $hostDatabaseReady = $true
                break
            }
        } catch {
        } finally {
            $client.Dispose()
        }
        Start-Sleep -Milliseconds 250
    }
    if (-not $hostDatabaseReady) {
        throw "PostgreSQL is healthy inside Docker, but Alauda cannot connect to ${postgresHost}:$postgresPort. Compose publishes PostgreSQL on the Docker host's loopback interface. For remote Docker, run the helper on that host or set ALAUDA_POSTGRES_HOST and ALAUDA_POSTGRES_PORT for an existing authorized port forward."
    }
    $urlHost = if ($postgresHost.Contains(":")) { "[$postgresHost]" } else { $postgresHost }
    $escapedPassword = [Uri]::EscapeDataString($postgresPassword)
    $databaseUrl = "postgres://registry:${escapedPassword}@${urlHost}:$postgresPort/registry?sslmode=disable"
} else {
    $databaseUrl = $StoragePath
}

$buildDate = [DateTime]::UtcNow.ToString("yyyy-MM-ddTHH:mm:ssZ", [Globalization.CultureInfo]::InvariantCulture)
$buildCommit = $null
$buildModified = $null
if (Get-Command git -ErrorAction SilentlyContinue) {
    try {
        $revision = git rev-parse HEAD 2>$null
        if ($LASTEXITCODE -eq 0 -and $revision -cmatch '^[0-9a-f]{7,64}$') {
            $buildCommit = $revision
            $changes = git status --porcelain 2>$null
            if ($LASTEXITCODE -eq 0) {
                $buildModified = ([bool]$changes).ToString().ToLowerInvariant()
            }
        }
    }
    catch {
        # Git metadata is optional, including when starting from an archive.
    }
}
$buildPackage = "github.com/company/service-registry/internal/buildinfo"
$buildFlags = @("-X $buildPackage.Date=$buildDate")
if ($buildCommit) { $buildFlags += "-X $buildPackage.Commit=$buildCommit" }
if ($buildModified) { $buildFlags += "-X $buildPackage.Modified=$buildModified" }

if (-not $SkipUiBuild) {
    $npmCommand = if ($IsWindows -or $PSVersionTable.PSEdition -eq "Desktop") { "npm.cmd" } else { "npm" }
    if (-not (Get-Command $npmCommand -ErrorAction SilentlyContinue)) {
        throw "npm is not available on PATH. Install Node.js/npm or run with -SkipUiBuild."
    }

    $webRoot = Join-Path $repoRoot "web"
    $webDist = Join-Path $webRoot "dist"
    $embeddedDist = Join-Path $repoRoot "internal\webstatic\dist"

    Write-Host "Building UI..."
    if (-not (Test-Path (Join-Path $webRoot "node_modules"))) {
        Push-Location $webRoot
        try {
            & $npmCommand install
        }
        finally {
            Pop-Location
        }
    }

    $buildInputs = @{
        BUILD_VERSION = $null
        BUILD_COMMIT = $buildCommit
        BUILD_DATE = $buildDate
        BUILD_MODIFIED = $buildModified
    }
    $previousBuildInputs = @{}
    Push-Location $webRoot
    try {
        foreach ($name in $buildInputs.Keys) {
            $previousBuildInputs[$name] = [Environment]::GetEnvironmentVariable($name)
            [Environment]::SetEnvironmentVariable($name, $buildInputs[$name])
        }
        & $npmCommand run build
        if ($LASTEXITCODE -ne 0) { throw "UI build failed (exit code $LASTEXITCODE)." }
    }
    finally {
        foreach ($name in $previousBuildInputs.Keys) {
            [Environment]::SetEnvironmentVariable($name, $previousBuildInputs[$name])
        }
        Pop-Location
    }

    $resolvedEmbeddedDist = [System.IO.Path]::GetFullPath($embeddedDist)
    $resolvedRepoRoot = [System.IO.Path]::GetFullPath($repoRoot)
    if (-not $resolvedEmbeddedDist.StartsWith($resolvedRepoRoot, [System.StringComparison]::OrdinalIgnoreCase)) {
        throw "Refusing to update UI assets outside the repository: $resolvedEmbeddedDist"
    }

    New-Item -ItemType Directory -Force -Path $embeddedDist | Out-Null
    Get-ChildItem -LiteralPath $embeddedDist -Force | Remove-Item -Recurse -Force
    Copy-Item -Path (Join-Path $webDist "*") -Destination $embeddedDist -Recurse -Force
    Write-Host "UI assets updated: internal\webstatic\dist"
    Write-Host ""
}

$storageDirectory = Split-Path -Parent $StoragePath
if ($storageDirectory) {
    New-Item -ItemType Directory -Force -Path $storageDirectory | Out-Null
}

$bootstrapCredentialPath = [System.IO.Path]::GetFullPath("$StoragePath.bootstrap-credential")
$bootstrapCredentialAlreadyExists = Test-Path -LiteralPath $bootstrapCredentialPath
if ($ResetDevPassword -and $bootstrapCredentialAlreadyExists) {
    Remove-Item -LiteralPath $bootstrapCredentialPath -Force
}

$env:REGISTRY_ADDRESS = $Address
$env:REGISTRY_PORT = "$Port"
$env:REGISTRY_STORAGE_PATH = $StoragePath
$env:REGISTRY_DEV_MODE = "true"
$env:REGISTRY_AUTH_ENABLED = "true"
$env:REGISTRY_BOOTSTRAP_CREDENTIAL_PATH = $bootstrapCredentialPath
$env:REGISTRY_RESET_DEV_BOOTSTRAP = if ($ResetDevPassword) { "true" } else { "false" }
$env:REGISTRY_TELEMETRY_ENABLED = "false"
$env:REGISTRY_LOG_LEVEL = "debug"

$url = if ($EnableAgents) {
    $agentEnvironment.REGISTRY_AGENTS_CORE_URL
} else {
    "http://$Address`:$Port"
}

$previousDatabaseUrl = $env:ALAUDA_DATABASE_URL
$previousStorageProvider = $env:ALAUDA_STORAGE_PROVIDER
$previousAgentEnvironment = @{}
try {
    $env:ALAUDA_STORAGE_PROVIDER = $DatabaseProvider
    $env:ALAUDA_DATABASE_URL = $databaseUrl
    foreach ($name in $agentEnvironment.Keys) {
        $previousAgentEnvironment[$name] = [Environment]::GetEnvironmentVariable($name)
        [Environment]::SetEnvironmentVariable($name, $agentEnvironment[$name])
    }
    Write-Host "Applying database migrations ($DatabaseProvider)..."
    & go run .\cmd\registry migrate up
    if ($LASTEXITCODE -ne 0) { throw "Database migrations failed." }
    $goCommand = Get-Command go -ErrorAction Stop
    $linkerArgument = '-ldflags="' + ($buildFlags -join ' ') + '"'
    $registryProcess = Start-Process -FilePath $goCommand.Source -ArgumentList @("run", "-buildvcs=false", $linkerArgument, ".\cmd\registry", "--dev") -NoNewWindow -PassThru
} finally {
    $env:ALAUDA_STORAGE_PROVIDER = $previousStorageProvider
    $env:ALAUDA_DATABASE_URL = $previousDatabaseUrl
    foreach ($name in $previousAgentEnvironment.Keys) {
        [Environment]::SetEnvironmentVariable($name, $previousAgentEnvironment[$name])
    }
}

Write-Host "Starting Service Registry in development mode..."
Write-Host "UI:      $url"
Write-Host "Health:  $url/healthz"
Write-Host "DB:      $DatabaseProvider"
if ($EnableAgents) {
    Write-Host "Agents:  Sign in over HTTPS and open Agents to create an enrollment token."
}
Write-Host ""
try {
    $credentialNeedsWait = $ResetDevPassword -or -not $bootstrapCredentialAlreadyExists
    if ($credentialNeedsWait) {
        $credentialReady = $false
        for ($attempt = 0; $attempt -lt 60; $attempt++) {
            if ($registryProcess.HasExited) {
                throw "Registry stopped before bootstrap completed (exit code $($registryProcess.ExitCode))."
            }
            if (Test-Path -LiteralPath $bootstrapCredentialPath) {
                $credentialReady = $true
                break
            }
            Start-Sleep -Milliseconds 500
        }
        if (-not $credentialReady) {
            throw "Timed out waiting for bootstrap credential file: $bootstrapCredentialPath"
        }
    }

    if ($credentialNeedsWait) {
        $credentialLines = Get-Content -LiteralPath $bootstrapCredentialPath
        if ($credentialLines.Count -lt 2 -or $credentialLines[0] -notmatch '^username: ') {
            throw "Bootstrap credential file has an invalid format: $bootstrapCredentialPath"
        }
        $bootstrapUsername = $credentialLines[0].Substring("username: ".Length)
        $bootstrapPassword = $credentialLines[1]
        Write-Host "Development bootstrap credential ready." -ForegroundColor Green
        Write-Host "Username: $bootstrapUsername" -ForegroundColor Yellow
        Write-Host "Temporary password: $bootstrapPassword" -ForegroundColor Yellow
        Write-Host "Credential file: $bootstrapCredentialPath"
        Write-Host "Change this password after signing in." -ForegroundColor Yellow
        Write-Host ""
    } else {
        Write-Host "Using the existing development credential. Pass -ResetDevPassword to rotate it." -ForegroundColor Cyan
        Write-Host ""
    }

    Write-Host "Press Ctrl+C to stop."
    Write-Host ""
    if ($OpenBrowser) {
        Start-Process $url
    }
    Wait-Process -InputObject $registryProcess
    if ($registryProcess.ExitCode -ne 0) {
        throw "Registry exited with code $($registryProcess.ExitCode)."
    }
}
finally {
    if (-not $registryProcess.HasExited) {
        Stop-Process -Id $registryProcess.Id -Force
    }
}
