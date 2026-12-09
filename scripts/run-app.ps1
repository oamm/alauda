[CmdletBinding()]
param(
    [string]$Address = "127.0.0.1",
    [int]$Port = 9700,
    [ValidateRange(0, 65535)]
    [int]$HttpPort = 9701,
    [string]$StoragePath,
    [Alias("Database")]
    [string]$DatabaseProvider = $(if ($env:ALAUDA_STORAGE_PROVIDER) { $env:ALAUDA_STORAGE_PROVIDER } else { "sqlite" }),
    [switch]$SkipUiBuild,
    [switch]$OpenBrowser,
    [switch]$ResetDevPassword,
    [switch]$EnableAgents,
    [string]$AgentCoreUrl,
    [string]$TlsCert,
    [string]$TlsKey,
    [switch]$ManagedTls,
    [ValidateSet("disabled", "auto", "manual")]
    [string]$TlsMode,
    [string]$TlsHosts
)

$ErrorActionPreference = "Stop"

$transportEnvironment = @{}
$bindHost = $Address.Trim('[', ']')
$wildcardBind = $bindHost -in @("0.0.0.0", "::")
$localHost = switch ($bindHost) {
    "0.0.0.0" { "127.0.0.1" }
    "::" { "::1" }
    default { $bindHost }
}
if ($Port -lt 1 -or $Port -gt 65535) { throw "-Port must be between 1 and 65535." }
if ($ManagedTls) {
    if ($TlsMode -and $TlsMode -ne "auto") { throw "-ManagedTls is an alias for -TlsMode auto." }
    $TlsMode = "auto"
}
if ($TlsMode) { $TlsMode = $TlsMode.ToLowerInvariant() }

if ($TlsCert -or $TlsKey) {
    if ($TlsMode -and $TlsMode -ne "manual") { throw "-TlsCert and -TlsKey require manual TLS." }
    if (-not $TlsCert -or -not $TlsKey) { throw "Supply both -TlsCert and -TlsKey." }
    $TlsMode = "manual"
    $certificateFile = Get-Item -LiteralPath $TlsCert -ErrorAction SilentlyContinue
    $privateKeyFile = Get-Item -LiteralPath $TlsKey -ErrorAction SilentlyContinue
    if ($certificateFile -isnot [System.IO.FileInfo] -or $privateKeyFile -isnot [System.IO.FileInfo]) {
        throw "-TlsCert and -TlsKey must point to existing PEM files."
    }
    $transportEnvironment.REGISTRY_TLS_CERT = $certificateFile.FullName
    $transportEnvironment.REGISTRY_TLS_KEY = $privateKeyFile.FullName
}
if ($TlsMode) { $transportEnvironment.REGISTRY_TLS_MODE = $TlsMode }
if ($TlsHosts) { $transportEnvironment.REGISTRY_TLS_HOSTS = $TlsHosts }

$advertisedUrl = $null
if ($EnableAgents) {
    if ($TlsMode -eq "disabled") { throw "-EnableAgents requires TLS. Choose -TlsMode auto or manual." }
    if ($TlsMode -eq "auto" -and -not $AgentCoreUrl -and -not $wildcardBind) {
        $AgentCoreUrl = [UriBuilder]::new("https", $localHost, $Port).Uri.GetLeftPart([UriPartial]::Authority)
    }
    $coreUri = $null
    if ($AgentCoreUrl -cnotmatch '^https://[^/?#@\\]+/?$' -or
        -not [Uri]::TryCreate($AgentCoreUrl, [UriKind]::Absolute, [ref]$coreUri)) {
        throw "-EnableAgents requires -AgentCoreUrl with the HTTPS origin that agents will reach, without a path, query, or credentials."
    }

    $advertisedUrl = $coreUri.GetLeftPart([UriPartial]::Authority)
    $transportEnvironment.REGISTRY_AGENTS_ENABLED = "true"
    $transportEnvironment.REGISTRY_AGENTS_CORE_URL = $advertisedUrl
} elseif ($AgentCoreUrl) {
    throw "Use -AgentCoreUrl with -EnableAgents."
}

$bindIP = $null
if ([System.Net.IPAddress]::TryParse($bindHost, [ref]$bindIP)) {
    $portCheck = [System.Net.Sockets.TcpListener]::new($bindIP, $Port)
    $portCheck.ExclusiveAddressUse = $true
    try { $portCheck.Start() }
    catch { throw "Cannot bind ${bindHost}:$Port. Stop the existing listener or choose a different -Port." }
    finally { $portCheck.Stop() }
}

$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
Set-Location $repoRoot

$DatabaseProvider = $DatabaseProvider.ToLowerInvariant()
if ($DatabaseProvider -eq "postgresql") { $DatabaseProvider = "postgres" }
if ($DatabaseProvider -notin @("postgres", "sqlite")) { throw "Unsupported database provider '$DatabaseProvider'. Supported values: postgres, sqlite." }

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    throw "Go is not available on PATH. Install the Go version specified in go.mod or add it to PATH, then run this script again."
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
if ($TlsMode -eq "auto") {
    $tlsDirectory = if ($env:REGISTRY_TLS_DIRECTORY) { $env:REGISTRY_TLS_DIRECTORY } else { "$StoragePath.tls" }
    $transportEnvironment.REGISTRY_TLS_DIRECTORY = $tlsDirectory
    $managedCaPath = Join-Path $tlsDirectory "ca.crt"
}
Write-Host "Alauda development | Storage: $DatabaseProvider"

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
$buildBranch = $null
if (Get-Command git -ErrorAction SilentlyContinue) {
    try {
        $revision = git rev-parse HEAD 2>$null
        if ($LASTEXITCODE -eq 0 -and $revision -cmatch '^[0-9a-f]{7,64}$') {
            $buildCommit = $revision
            $buildBranch = git symbolic-ref --short HEAD 2>$null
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
$buildFlags = @("-X $buildPackage.Date=$buildDate", "-X $buildPackage.Type=local")
if ($buildBranch) { $buildFlags += "-X $buildPackage.Branch=$buildBranch" }
if ($buildCommit) { $buildFlags += "-X $buildPackage.Commit=$buildCommit" }
if ($buildModified) { $buildFlags += "-X $buildPackage.Modified=$buildModified" }

$webRoot = Join-Path $repoRoot "web"
$webDist = Join-Path $webRoot "dist"
$embeddedDist = Join-Path $repoRoot "internal/webstatic/dist"

if (-not $SkipUiBuild) {
    $npmCommand = if ($IsWindows -or $PSVersionTable.PSEdition -eq "Desktop") { "npm.cmd" } else { "npm" }
    if (-not (Get-Command $npmCommand -ErrorAction SilentlyContinue)) {
        throw "npm is not available on PATH. Install Node.js/npm or run with -SkipUiBuild."
    }

    $lockHash = (Get-FileHash -LiteralPath (Join-Path $webRoot "package-lock.json")).Hash
    $dependencyStamp = Join-Path $webRoot "node_modules/.alauda-package-lock"
    if (!(Test-Path -LiteralPath $dependencyStamp) -or (Get-Content -LiteralPath $dependencyStamp -Raw).Trim() -ne $lockHash) {
        Write-Host "Installing UI dependencies from package-lock.json..."
        Push-Location $webRoot
        try {
            & $npmCommand ci
            if ($LASTEXITCODE -ne 0) { throw "UI dependency installation failed (exit code $LASTEXITCODE)." }
            Set-Content -LiteralPath $dependencyStamp -Value $lockHash
        }
        finally {
            Pop-Location
        }
    }

    Write-Host "Building UI..."
    $buildInputs = @{
        BUILD_VERSION = $null
        BUILD_TYPE = "local"
        BUILD_BRANCH = $buildBranch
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
} else {
    Write-Host "Reusing web/dist because -SkipUiBuild was supplied."
}
if (!(Test-Path -LiteralPath (Join-Path $webDist "index.html") -PathType Leaf) -or
    !(Get-ChildItem -LiteralPath (Join-Path $webDist "assets") -Filter "*.js" -File -ErrorAction SilentlyContinue | Select-Object -First 1)) {
    throw "No built UI found in web/dist. Run the launcher without -SkipUiBuild."
}

# Embed this build without copying artifacts over the tracked frontend entry file.
$overlay = @{}
Get-ChildItem -LiteralPath $embeddedDist -Recurse -File | ForEach-Object { $overlay[$_.FullName] = "" }
Get-ChildItem -LiteralPath $webDist -Recurse -File | ForEach-Object {
    $relativePath = $_.FullName.Substring($webDist.Length + 1)
    $overlay[(Join-Path $embeddedDist $relativePath)] = $_.FullName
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

$launchEnvironment = $transportEnvironment + @{
    REGISTRY_ADDRESS = $bindHost
    REGISTRY_PORT = "$Port"
    REGISTRY_HTTP_PORT = "$HttpPort"
    REGISTRY_STORAGE_PATH = $StoragePath
    REGISTRY_DEV_MODE = "true"
    REGISTRY_AUTH_ENABLED = "true"
    REGISTRY_BOOTSTRAP_CREDENTIAL_PATH = $bootstrapCredentialPath
    REGISTRY_RESET_DEV_BOOTSTRAP = if ($ResetDevPassword) { "true" } else { "false" }
    REGISTRY_TELEMETRY_ENABLED = "false"
    REGISTRY_LOG_LEVEL = "debug"
    ALAUDA_STORAGE_PROVIDER = $DatabaseProvider
    ALAUDA_DATABASE_URL = $databaseUrl
}
$previousLaunchEnvironment = @{}
$registryBinary = Join-Path ([IO.Path]::GetTempPath()) ("alauda-dev-" + [guid]::NewGuid().ToString("N") + ".exe")
$overlayPath = [IO.Path]::ChangeExtension($registryBinary, ".json")
$registryProcess = $null
try {
    $overlayJson = @{ Replace = $overlay } | ConvertTo-Json -Compress
    [IO.File]::WriteAllText($overlayPath, $overlayJson, [Text.UTF8Encoding]::new($false))
    foreach ($name in $launchEnvironment.Keys) {
        $previousLaunchEnvironment[$name] = [Environment]::GetEnvironmentVariable($name)
        [Environment]::SetEnvironmentVariable($name, $launchEnvironment[$name])
    }
    Write-Host "Building and starting Alauda Core..."
    & go build -overlay $overlayPath -buildvcs=false -ldflags ($buildFlags -join ' ') -o $registryBinary ./cmd/registry
    if ($LASTEXITCODE -ne 0) { throw "Core build failed (exit code $LASTEXITCODE)." }
    & $registryBinary version
    if ($LASTEXITCODE -ne 0) { throw "Could not read the development build identity (exit code $LASTEXITCODE)." }
    $registryProcess = Start-Process -FilePath $registryBinary -NoNewWindow -PassThru
    # Keep the process handle open so Windows can report the exit code after a fast failure.
    $null = $registryProcess.Handle

    $deadline = [DateTime]::UtcNow.AddSeconds(40)
    $url = $null
    while ([DateTime]::UtcNow -lt $deadline) {
        if ($registryProcess.HasExited) {
            $registryProcess.WaitForExit()
            $exitCode = $registryProcess.ExitCode
            $exitDetail = if ($null -eq $exitCode) { "" } else { " (exit code $exitCode)" }
            throw ("Core stopped before readiness$exitDetail. See the startup diagnostic above. " +
                   "If Network names a legacy Allow, review and disable it through the previous release before retrying this database. " +
                   "Use -StoragePath with a new SQLite file for a separate development instance. " +
                   "See docs/NETWORK_AUTHORIZATION.md#existing-installations.")
        }
        $ErrorActionPreference = "Continue"
        try {
            $verifiedOrigin = & $registryBinary probe --print-url 2>$null
            $probeExitCode = $LASTEXITCODE
        } finally { $ErrorActionPreference = "Stop" }
        if ($probeExitCode -eq 0 -and -not $registryProcess.HasExited) {
            $url = $verifiedOrigin
            break
        }
        Start-Sleep -Milliseconds 500
    }
    if (-not $url) { throw "Core did not pass the readiness check for its configured transport. Check the startup diagnostics." }

    Write-Host "UI:      $url"
    Write-Host "Health:  $url/healthz"
    Write-Host "DB:      $DatabaseProvider"
    Write-Host "Network: Administration > Network > Network policies. Fresh databases deny outbound monitoring until a rule allows it."
    if ($managedCaPath) {
        Write-Host "TLS CA:  $managedCaPath"
        Write-Host "Trust this public CA in your browser's trust store before signing in."
        if ($EnableAgents) {
            Write-Host "Agent trust: use the public CA with enroll --server-ca, or install it in the agent host's trust store for join."
        }
    }
    if ($EnableAgents) {
        Write-Host "Agents:  $advertisedUrl (open Agents to create an enrollment token)"
    }
    if ($ResetDevPassword -or -not $bootstrapCredentialAlreadyExists) {
        Write-Host "Read the initial development credential from $bootstrapCredentialPath. Change it after signing in."
    } else {
        Write-Host "Using the existing development credential. Pass -ResetDevPassword to rotate it." -ForegroundColor Cyan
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
    if ($registryProcess -and -not $registryProcess.HasExited) {
        Stop-Process -Id $registryProcess.Id -Force
        $registryProcess.WaitForExit()
    }
    foreach ($name in $previousLaunchEnvironment.Keys) {
        [Environment]::SetEnvironmentVariable($name, $previousLaunchEnvironment[$name])
    }
    if (Test-Path -LiteralPath $overlayPath) {
        Remove-Item -LiteralPath $overlayPath -Force
    }
    if (Test-Path -LiteralPath $registryBinary) {
        Remove-Item -LiteralPath $registryBinary -Force
    }
}
