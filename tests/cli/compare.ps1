# Compare two CLI binaries against fresh copies of the same fixture.
param(
    [Parameter(Mandatory)][string]$Baseline,
    [Parameter(Mandatory)][string]$Candidate
)
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$baselinePath = (Resolve-Path $Baseline).Path
$candidatePath = (Resolve-Path $Candidate).Path
$work = Join-Path $repo '.temp/compare'
$runTemp = Join-Path $work 'tmp'
New-Item -ItemType Directory -Force $runTemp | Out-Null
$project = Join-Path $work 'project'
$fixture = Join-Path $repo 'tests/data/project'
$report = [Collections.Generic.List[string]]::new()

function Reset-Project {
    if (Test-Path $project) { Remove-Item -Recurse -Force $project }
    Copy-Item $fixture $project -Recurse
}

function Invoke-CLI {
    param([string]$Binary, [string[]]$Arguments)
    $info = [Diagnostics.ProcessStartInfo]::new()
    $info.FileName = $Binary
    $info.WorkingDirectory = $project
    $info.UseShellExecute = $false
    $info.RedirectStandardOutput = $true
    $info.RedirectStandardError = $true
    $info.StandardOutputEncoding = [Text.Encoding]::UTF8
    $info.StandardErrorEncoding = [Text.Encoding]::UTF8
    $info.Environment['EGA_NO_UPDATE_CHECK'] = '1'
    foreach ($name in @('TEMP', 'TMP', 'TMPDIR')) { $info.Environment[$name] = $runTemp }
    foreach ($argument in @('--root', $project, '--no-update-check') + $Arguments) {
        $info.ArgumentList.Add($argument)
    }
    $process = [Diagnostics.Process]::Start($info)
    try {
        $stdout = $process.StandardOutput.ReadToEndAsync()
        $stderr = $process.StandardError.ReadToEndAsync()
        if (!$process.WaitForExit(30000)) {
            $process.Kill($true)
            throw "CLI timeout: $Arguments"
        }
        [pscustomobject]@{
            Code = $process.ExitCode
            Out = $stdout.GetAwaiter().GetResult()
            Error = $stderr.GetAwaiter().GetResult()
        }
    } finally {
        $process.Dispose()
    }
}

function File-Snapshot {
    @(Get-ChildItem $project -Recurse -File | ForEach-Object {
        $relative = [IO.Path]::GetRelativePath($project, $_.FullName).Replace('\', '/')
        "$relative $((Get-FileHash $_.FullName -Algorithm SHA256).Hash)"
    } | Sort-Object) -join "`n"
}

$cases = @(
    @{ Name = 'version'; Args = @('version') },
    @{ Name = 'help'; Args = @('--help') },
    @{ Name = 'config-help'; Args = @('config', '--help') },
    @{ Name = 'bench-help'; Args = @('bench', '--help') },
    @{ Name = 'firmware-help'; Args = @('firmware', '--help') },
    @{ Name = 'config-check-robot'; Args = @('config', 'check', 'robot') },
    @{ Name = 'config-check-test'; Args = @('config', 'check', 'test') },
    @{ Name = 'config-show-robot'; Args = @('config', 'show', 'robot') },
    @{ Name = 'config-show-test'; Args = @('config', 'show', 'test') },
    @{ Name = 'generate-robot'; Args = @('config', 'generate', 'robot') },
    @{ Name = 'generate-test'; Args = @('config', 'generate', 'test') },
    @{ Name = 'generate-all'; Args = @('config', 'generate', '--all') },
    @{ Name = 'generate-repeat'; Prepare = @('config', 'generate', '--all'); Args = @('config', 'generate', '--all') },
    @{ Name = 'generated-check-missing'; Args = @('generated', 'check', '--all') },
    @{ Name = 'generated-check-current'; Prepare = @('config', 'generate', '--all'); Args = @('generated', 'check', '--all') },
    @{ Name = 'generate-stale'; Prepare = @('config', 'generate', '--all'); StaleFile = $true; Args = @('config', 'generate', '--all') },
    @{ Name = 'unknown-command'; Args = @('missing-command') },
    @{ Name = 'unknown-target'; Args = @('config', 'check', 'missing') },
    @{ Name = 'invalid-target'; Args = @('config', 'check', '../robot') },
    @{ Name = 'invalid-format'; Args = @('--format', 'invalid', 'config', 'check') },
    @{ Name = 'variable-id'; Args = @('var', 'read', '256') },
    @{ Name = 'invalid-message-id'; Args = @('debug', 'send', '--id', '0x100', '--hex', '00') },
    @{ Name = 'invalid-payload'; Args = @('debug', 'send', '--id', '0x20', '--hex', 'GG') },
    @{ Name = 'conflicting-encoding'; Args = @('debug', 'send', '--id', '0x20', '--hex', '00', '--text', 'test') },
    @{ Name = 'missing-bench-run'; Args = @('bench', 'inspect', 'missing-run') },
    @{ Name = 'missing-analysis'; Args = @('bench', 'analyze', 'missing-run') },
    @{ Name = 'invalid-yaml'; InvalidYaml = $true; Args = @('config', 'check', 'robot') }
)

$failures = 0
foreach ($case in $cases) {
    $runs = @()
    foreach ($binary in @($baselinePath, $candidatePath)) {
        Reset-Project
        if ($case.InvalidYaml) {
            Set-Content -Encoding utf8NoBOM (Join-Path $project 'config/targets/robot.yaml') 'schema_version: ['
        }
        if ($case.Prepare) {
            $prepared = Invoke-CLI $binary $case.Prepare
            if ($prepared.Code -ne 0) { throw "Preparation failed: $($prepared.Error)" }
        }
        if ($case.StaleFile) {
            Set-Content -Encoding utf8NoBOM (Join-Path $project 'app/generated/stale.hpp') '// stale generated file'
        }
        $result = Invoke-CLI $binary $case.Args
        $runs += [pscustomobject]@{ Result = $result; Files = File-Snapshot }
    }
    $differences = @()
    if ($runs[0].Result.Code -ne $runs[1].Result.Code) { $differences += 'exit code' }
    if ($runs[0].Result.Out -cne $runs[1].Result.Out) { $differences += 'stdout' }
    if ($runs[0].Result.Error -cne $runs[1].Result.Error) { $differences += 'stderr' }
    if ($runs[0].Files -cne $runs[1].Files) { $differences += 'files' }
    $label = if ($differences.Count) { 'FAIL'; $failures++ } else { 'PASS' }
    $line = "$label $($case.Name) (exit $($runs[0].Result.Code)) $($differences -join ', ')"
    Write-Host $line
    $report.Add($line)
    if ($differences.Count) {
        foreach ($run in $runs) {
            $report.Add("exit=$($run.Result.Code)`nstdout:`n$($run.Result.Out)`nstderr:`n$($run.Result.Error)`nfiles:`n$($run.Files)")
        }
    }
}
$report.Add("$($cases.Count) cases, $failures differences")
$report | Set-Content -Encoding utf8NoBOM (Join-Path $work 'report.txt')
if ($failures) { throw "$failures CLI comparisons differ; see .temp/compare/report.txt" }
