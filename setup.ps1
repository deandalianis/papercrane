<#
Sets up papercrane on Windows: the Claude Code plugin, and papercrane, the queue
for builds and tests. Run it again at any time: it adds what is missing, and replaces
papercrane with the version in this folder, so run git pull first.

  powershell -ExecutionPolicy Bypass -File setup.ps1
  powershell -ExecutionPolicy Bypass -File setup.ps1 -Only queue
  powershell -ExecutionPolicy Bypass -File setup.ps1 -Check
#>
param(
    [ValidateSet('all', 'plugin', 'queue')] [string] $Only = 'all',
    [switch] $Check,  # only look at what is there and change nothing
    [switch] $Yes     # take every suggestion of papercrane's setup without asking
)
$ErrorActionPreference = 'Stop'
$repo = 'deandalianis/papercrane'
$plugin = 'papercrane@papercrane'
$missing = @()

function Say($text, $color = 'Gray') { Write-Host $text -ForegroundColor $color }

# Runs a program and returns its output, or $null if it is missing or fails. The
# "python" that Windows puts in place of a real one fails, so it counts as missing.
function Ask-Program($name, [string[]] $arguments) {
    if (-not (Get-Command $name -CommandType Application -ErrorAction SilentlyContinue)) { return $null }
    $ErrorActionPreference = 'Continue'
    $out = & $name @arguments 2>&1 | Out-String
    if ($LASTEXITCODE -ne 0) { return $null }
    return $out.Trim()
}

function Need($title, $found, $wanted, $package) {
    if ($found) { Say "  ok       $title  ($found)"; return }
    Say "  missing  $title, for $wanted. Install it with: winget install -e --id $package" 'Yellow'
    $script:missing += $title
}

Say 'Looking at what is installed' 'Cyan'
Need 'Git' (Ask-Program 'git' @('--version')) 'worktrees and updates' 'Git.Git'
if ($Only -ne 'queue') {
    $python = Ask-Program 'python' @('-c', 'import sys; print(sys.version.split()[0] if sys.version_info[0] == 3 else exit(1))')
    Need 'Python 3' $python 'the hooks of the plugin' 'Python.Python.3.14'
}
if ($Only -ne 'plugin') {
    $go = Ask-Program 'go' @('env', 'GOVERSION')
    if ($go -match '^go(\d+)\.(\d+)' -and ([int] $Matches[1] -lt 1 -or ([int] $Matches[1] -eq 1 -and [int] $Matches[2] -lt 26))) { $go = $null }
    Need 'Go 1.26 or newer' $go 'building papercrane' 'GoLang.Go'
}
$claude = Ask-Program 'claude' @('--version')
$papercrane = Join-Path $env:LOCALAPPDATA 'papercrane\bin\papercrane.exe'
if (Test-Path $papercrane) { Say "  ok       $(& $papercrane version), already installed" }

if ($missing) {
    Say "`nInstall what is missing, open a new terminal and run this again." 'Yellow'
    exit 1
}
if ($Check) { Say "`nEverything that is needed is there." 'Green'; exit 0 }

if ($Only -ne 'plugin') {
    Say "`nBuilding papercrane" 'Cyan'
    $dir = Join-Path ([IO.Path]::GetTempPath()) ('papercrane-setup-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory $dir | Out-Null
    $failed = $null
    try {
        Push-Location $PSScriptRoot
        try {
            & go build -trimpath -ldflags '-s -w' -o (Join-Path $dir 'papercrane.exe') ./cmd/papercrane
            if ($LASTEXITCODE -ne 0) { $failed = 'papercrane could not be built.' }
        } finally { Pop-Location }
        if (-not $failed) {
            $options = @('setup')
            if ($Yes) { $options += '--yes' }
            & (Join-Path $dir 'papercrane.exe') @options
            if ($LASTEXITCODE -ne 0) { $failed = 'The setup of papercrane did not finish. The reason is above.' }
        }
    } finally { Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue }
    if ($failed) { Say $failed 'Red'; exit 1 }
}

if ($Only -ne 'queue') {
    Say "`nThe Claude Code plugin" 'Cyan'
    $done = $false
    if ($claude) {
        $ErrorActionPreference = 'Continue'
        & claude plugin marketplace add $repo
        & claude plugin install $plugin
        $done = $LASTEXITCODE -eq 0
        $ErrorActionPreference = 'Stop'
    }
    if ($done) {
        Say 'Installed. Restart your Claude Code sessions.'
    } else {
        Say 'Type these two lines in a Claude Code session:'
        Say "  /plugin marketplace add $repo" 'White'
        Say "  /plugin install $plugin" 'White'
    }
    Say 'To get new versions by themselves, turn on auto-update for it: /plugin, then Marketplaces.'
    Say 'Work items are kept in Plane, so connect the Plane MCP server too.'
    Say 'Then, in a project, tell Claude: set up this project for the agent workflow'
}
Say "`nDone." 'Green'
