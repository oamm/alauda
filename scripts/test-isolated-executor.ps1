param([Parameter(Mandatory)][string]$Binary)
$ErrorActionPreference = 'Stop'
$executable = (Resolve-Path -LiteralPath $Binary).Path
function Invoke-FixtureProcess([string]$Arguments) {
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = $executable
    $start.Arguments = $Arguments
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardOutput = $true
    $process = [Diagnostics.Process]::Start($start)
    try {
        $output = $process.StandardOutput.ReadToEndAsync()
        if (!$process.WaitForExit(20000)) {
            $process.Kill()
            throw 'Fixture process exceeded the test deadline'
        }
        if ($process.ExitCode -ne 0) { throw 'Fixture process returned a failure' }
        return $output.GetAwaiter().GetResult()
    } finally { $process.Dispose() }
}
$fixtureRoot = [IO.Path]::GetTempPath()
$fixtureName = 'alauda-exec-' + [Guid]::NewGuid().ToString('N')
$fixture = Join-Path $fixtureRoot $fixtureName
New-Item -Path $fixture -ItemType Directory | Out-Null
$listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
try {
    $listener.Start()
    $policy = @{
        executorId = [guid]::NewGuid().ToString()
        networks = @('127.0.0.1/32')
        timeoutSeconds = 15
        definition = @{
            configurationId = [guid]::NewGuid().ToString()
            serviceId = [guid]::NewGuid().ToString()
            environmentId = [guid]::NewGuid().ToString()
            host = '127.0.0.1'
            port = $listener.LocalEndpoint.Port
            protocol = 'tcp'
            verificationObjective = 'NetworkReachability'
        }
    }
    $policyPath = Join-Path $fixture 'policy.json'
    $requestPath = Join-Path $fixture 'request.json'
    [IO.File]::WriteAllText($policyPath, ($policy | ConvertTo-Json))
    $raw = Invoke-FixtureProcess ('-policy "{0}" -revisions' -f $policyPath)
    $revisions = $raw | ConvertFrom-Json
    $request = @{
        configurationRevision = $revisions.configurationRevision
        policyRevision = $revisions.policyRevision
        executionId = [guid]::NewGuid().ToString()
        executorId = $policy.executorId
        configurationId = $policy.definition.configurationId
        deadlineUtc = [datetime]::UtcNow.AddSeconds(10).ToString('o')
    }
    [IO.File]::WriteAllText($requestPath, ($request | ConvertTo-Json))
    $raw = Invoke-FixtureProcess ('-policy "{0}" -request "{1}"' -f $policyPath,$requestPath)
    $diagnostic = ($raw | ConvertFrom-Json).diagnostic
    if ($diagnostic.executionSource.type -ne 'IsolatedExecutor' -or $diagnostic.executionId -ne $request.executionId -or $diagnostic.evidence.checkOutcome -ne 'Passed' -or $diagnostic.evidence.operationalHealth -ne 'NotApplicable' -or !$listener.Pending()) {
        throw 'Process evidence or observed connection differed from the installed check'
    }
    $listener.AcceptTcpClient().Dispose()
    Write-Output 'Independent process verified: authorized loopback TCP, matching execution ID and source.'
} finally {
    $listener.Stop()
    $actual = (Resolve-Path -LiteralPath $fixture).Path
    $expected = [IO.Path]::GetFullPath((Join-Path $fixtureRoot $fixtureName))
    if ($actual -ne $expected -or $fixtureName -notmatch '^alauda-exec-[0-9a-f]{32}$') { throw 'Unexpected fixture cleanup path' }
    Remove-Item -LiteralPath $actual -Recurse -Force
}
