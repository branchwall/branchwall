<#
.SYNOPSIS
  Install branchwall-agent for the current Windows user. Never needs admin.

.DESCRIPTION
  Downloads branchwall-agent_windows_amd64.exe from the GitHub Releases of
  branchwall/branchwall (or from -From, or as a fallback from the server
  that served this script; see below), checks it against the release's
  checksums.txt (SHA-256), installs it to
  %LOCALAPPDATA%\Programs\branchwall\branchwall-agent.exe and prints the
  join command. It does not change PATH: the hooks join writes call the
  agent by its full path, and so do the commands the script prints.

  Given a join code from the settings page (the first argument, or -Code),
  it runs branchwall-agent join with it after installing, so the machine is
  connected in one step. The code works once and expires after 30 minutes;
  the agent's token is never shown. Served by a Branchwall server
  (/install.ps1), the script knows that server's address: the server writes
  it into the $ServedBy line below, the only line that differs from the
  repo's copy. When that server also serves agent releases, its copy is
  the fallback if the download from GitHub fails. -Server still wins.

  $env:BRANCHWALL_PRIVACY_OFF (e.g. "remote,os" or "minimal"), when set, is
  saved by join as this machine's choice of fields not to send
  (branchwall-agent privacy changes it later).

  checksums.txt is signed by the release workflow (checksums.txt.sig,
  Ed25519). After the SHA-256 check the script checks that signature against
  the release key built into it ($ReleaseKey below, the same as
  deploy/release-key.pub), using openssl.exe: from PATH, or the copy that
  ships with Git for Windows. A signature is required for every source,
  -From included; -NoRequireSignature is the only way to install without
  one. A signature that is present and wrong always stops the install.
  Without a usable openssl.exe: install Git for Windows (or OpenSSL 3), or
  check the files by hand (docs/releasing.md) and pass -NoRequireSignature.
  The signed checksums.txt names its release ("# version: vX.Y.Z"), which
  must match -Version when given.

  -Tool picks the AI tools to hook: claude-code, codex, copilot, as a
  comma list (-Tool claude-code,copilot). The script checks the names and
  passes them to branchwall-agent join --tool. Without it join picks: every
  tool it finds on a first join; on a machine that already reports from
  some tools (an update), exactly those again.

  -From should be an https:// URL. A plain http:// one works, with a
  warning: the signature check still catches a changed binary.

  Where the binary comes from:
    -From <url>   from <url> only: <url>/<asset>, <url>/checksums.txt and
                  <url>/checksums.txt.sig (a mirror, or a Branchwall server
                  that serves the release files). No GitHub access needed,
                  and nothing else is tried if it fails.
    otherwise     GitHub Releases first, the first of these that applies:
                    $env:GH_TOKEN / GITHUB_TOKEN  sent as an Authorization
                      header to the GitHub API (for a private fork, or to
                      avoid GitHub's rate limit on shared addresses)
                    gh CLI, if installed and logged in (gh auth login)
                    anonymously (the usual case)
                  If that fails and the script was served by a Branchwall
                  server that serves agent releases (/install.ps1,
                  $ServedDist below), it says so and downloads that server's
                  copy instead: <server>/api/v1/agent/download/<version>, or
                  .../latest without -Version (so the server's latest, which
                  may differ from GitHub's). The output names the source and
                  the release installed.
  Every source gets the same checks: SHA-256, the signature and the
  version. A download that fails a check stops the install; only a failed
  download from GitHub moves on to the server.

.EXAMPLE
  powershell -ExecutionPolicy Bypass -File install-agent.ps1
.EXAMPLE
  $env:GH_TOKEN = "github_pat_..."; .\install-agent.ps1 -Version v0.3.0 -Server https://branchwall.example -Token bw_...
.EXAMPLE
  .\install-agent.ps1 -From https://branchwall.example/download
.EXAMPLE
  # straight from a Branchwall server, in one line, joining with a code (it never prompts)
  & ([scriptblock]::Create((irm https://branchwall.example/install.ps1))) BWJ-XXXX-XXXX-XXXX
.EXAMPLE
  # the same, hooking only Claude Code and Copilot CLI
  & ([scriptblock]::Create((irm https://branchwall.example/install.ps1))) -Tool claude-code,copilot BWJ-XXXX-XXXX-XXXX
.EXAMPLE
  # remove: runs branchwall-agent leave, deletes the binary, and takes the
  # folder off the user PATH if an older version of this script put it there
  .\install-agent.ps1 -Uninstall
#>
[CmdletBinding(PositionalBinding = $false)]
param(
  [Parameter(Position = 0)]
  [string]$Code = "",
  [string]$Version = "",
  [string]$Dir = (Join-Path $env:LOCALAPPDATA "Programs\branchwall"),
  [string]$From = "",
  [string]$Server = "<server-url>",
  [string]$Token = "<token>",
  [string[]]$Tool = @(),
  [switch]$Uninstall,
  [switch]$RequireSignature,
  [switch]$NoRequireSignature
)

$ErrorActionPreference = "Stop"
$ServedBy = ''; $ServedDist = ''  # filled in by the server that serves this script
$ProgressPreference = "SilentlyContinue"   # Invoke-WebRequest is very slow with the progress bar
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$Repo = "branchwall/branchwall"
$GitHub = "https://github.com"
$Api = "https://api.github.com/repos/$Repo"
# Ed25519 public key that signs checksums.txt: deploy/release-key.pub.
$ReleaseKey = "Pv4gMkEXK5aKo05q313k5J+sFwHKNKIz7rCg2ndthzk="

# throw, not exit: run from a scriptblock (the one-line install), exit would
# close the user's PowerShell window. Run with -File, it still exits 1.
function Fail($msg) { Write-Host "install-agent: $msg" -ForegroundColor Red; throw "install-agent: $msg" }

# -Tool: every name must be one join knows (internal/agent ToolByID; a
# test keeps them in step), checked before downloading. "-Tool a,b" arrives
# as two strings, "-Tool 'a,b'" as one: both work.
$ToolIds = @("claude-code", "claude", "codex", "copilot", "copilot-cli", "github-copilot")
$ToolArg = ""
if ($Tool.Count -gt 0) {
  if ($Uninstall) { Fail "-Tool does not go with -Uninstall (to unhook one tool: branchwall-agent leave --tool <tool>)" }
  $toolList = @($Tool | ForEach-Object { "$_" -split "," } | ForEach-Object { $_.Trim().ToLowerInvariant() } | Where-Object { $_ })
  if ($toolList.Count -eq 0) { Fail "-Tool needs a value (claude-code, codex, copilot)" }
  foreach ($t in $toolList) {
    if ($ToolIds -notcontains $t) { Fail "unknown tool: $t (known: claude-code, codex, copilot)" }
  }
  $ToolArg = $toolList -join ","
}
$ToolFlag = if ($ToolArg) { " --tool $ToolArg" } else { "" }

if ($Uninstall) {
  $dest = Join-Path $Dir "branchwall-agent.exe"
  if (Test-Path $dest) {
    & $dest leave
    if ($LASTEXITCODE -ne 0) { Write-Host "note: leave reported a problem (see above); removing the binary anyway" }
    Remove-Item -Force $dest
    # Left by branchwall-agent update (the old binary, and a failed download).
    Remove-Item -Force -ErrorAction SilentlyContinue "$dest.previous", (Join-Path $Dir "branchwall-agent.new.exe")
    Write-Host "removed $dest"
  } else {
    Write-Host "no branchwall-agent.exe in $Dir (use -Dir if you installed it elsewhere)"
  }
  $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
  if ($userPath -and (($userPath -split ";") -contains $Dir)) {
    [Environment]::SetEnvironmentVariable("Path", (($userPath -split ";") | Where-Object { $_ -and $_ -ne $Dir }) -join ";", "User")
    Write-Host "removed $Dir from your user PATH"
  }
  return
}

# Served by a Branchwall server: join that server (-Server still wins).
# The download still comes from GitHub first; see "download" below.
if ($ServedBy -and $Server -eq "<server-url>") { $Server = $ServedBy }
if ($Code) {
  if ($Code -notmatch '^[A-Za-z0-9-]+$') { Fail "that does not look like a join code: $Code" }
  if ($Server -eq "<server-url>") { Fail "a join code needs the server's address: add -Server https://<your-server>" }
}

if ($From) {
  if ($From -match '^http://') {
    Write-Host "warning: -From $From is plain http: anyone on the way can see and change the download. The release signature is still checked, so a changed binary is refused." -ForegroundColor Yellow
  } elseif ($From -notmatch '^https://') {
    Fail "-From needs an https:// (or http://) URL"
  }
}

# ---------------------------------------------------------------- platform
$arch = $env:PROCESSOR_ARCHITEW6432
if (-not $arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
switch ($arch) {
  "AMD64" { $goarch = "amd64" }
  "ARM64" { $goarch = "amd64"; Write-Host "note: no native arm64 build yet; using amd64 (runs under emulation)." }
  default { Fail "unsupported CPU $arch" }
}
$Asset = "branchwall-agent_windows_$goarch.exe"
Write-Host "platform: windows/$goarch"

$Tmp = Join-Path ([IO.Path]::GetTempPath()) ("branchwall-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $Tmp | Out-Null
# Required for every source unless -NoRequireSignature (-RequireSignature
# is the default, kept for old command lines).
$sigRequired = -not $NoRequireSignature

try {
  # ---------------------------------------------------------------- download
  $ghToken = if ($env:GH_TOKEN) { $env:GH_TOKEN } elseif ($env:GITHUB_TOKEN) { $env:GITHUB_TOKEN } else { "" }
  $ghOk = $false
  if (Get-Command gh -ErrorAction SilentlyContinue) {
    # Windows PowerShell turns native stderr into errors; don't let that stop us.
    $eap = $ErrorActionPreference; $ErrorActionPreference = "Continue"
    try { & gh auth status *> $null; $ghOk = ($LASTEXITCODE -eq 0) } catch { $ghOk = $false }
    $ErrorActionPreference = $eap
  }

  # Each attempt downloads into a new folder of its own, so nothing a failed
  # attempt left behind can end up in the next one.
  function New-AttemptDir($name) {
    $d = Join-Path $Tmp $name
    New-Item -ItemType Directory -Path $d | Out-Null
    return $d
  }

  # <base>/<asset>, <base>/checksums.txt and, when there,
  # <base>/checksums.txt.sig into $dir. Throws when either of the first two fails.
  function Get-FromUrl($base, $dir) {
    Invoke-WebRequest -UseBasicParsing -Uri "$base/$Asset" -OutFile (Join-Path $dir $Asset)
    Invoke-WebRequest -UseBasicParsing -Uri "$base/checksums.txt" -OutFile (Join-Path $dir "checksums.txt")
    $sig = Join-Path $dir "checksums.txt.sig"
    try { Invoke-WebRequest -UseBasicParsing -Uri "$base/checksums.txt.sig" -OutFile $sig }
    catch { Remove-Item -Force $sig -ErrorAction SilentlyContinue }
  }

  # The release from GitHub into $dir, with GH_TOKEN, the gh CLI or
  # anonymously. Throws, saying what went wrong, when it cannot.
  function Get-FromGitHub($dir) {
    if ($ghToken) {
      Write-Host "downloading from GitHub with GH_TOKEN"
      $h = @{ Authorization = "Bearer $ghToken"; Accept = "application/vnd.github+json"; "User-Agent" = "branchwall-install" }
      $rel = if ($Version) { "$Api/releases/tags/$Version" } else { "$Api/releases/latest" }
      try { $release = Invoke-RestMethod -Uri $rel -Headers $h } catch { throw "could not read the release from GitHub (check the token can read $Repo): $_" }
      $a = $release.assets | Where-Object { $_.name -eq $Asset } | Select-Object -First 1
      $s = $release.assets | Where-Object { $_.name -eq "checksums.txt" } | Select-Object -First 1
      if (-not $a) { throw "the GitHub release has no $Asset" }
      if (-not $s) { throw "the GitHub release has no checksums.txt" }
      $h.Accept = "application/octet-stream"
      # The API answers with a redirect to signed storage; Invoke-WebRequest
      # does not resend Authorization to the other host.
      Invoke-WebRequest -UseBasicParsing -Uri $a.url -Headers $h -OutFile (Join-Path $dir $Asset)
      Invoke-WebRequest -UseBasicParsing -Uri $s.url -Headers $h -OutFile (Join-Path $dir "checksums.txt")
      $g = $release.assets | Where-Object { $_.name -eq "checksums.txt.sig" } | Select-Object -First 1
      if ($g) { Invoke-WebRequest -UseBasicParsing -Uri $g.url -Headers $h -OutFile (Join-Path $dir "checksums.txt.sig") }
    }
    elseif ($ghOk) {
      Write-Host "downloading from GitHub with the gh CLI"
      $ghArgs = @("release", "download")
      if ($Version) { $ghArgs += $Version }
      $ghArgs += @("--repo", $Repo, "--dir", $dir, "--pattern", $Asset, "--pattern", "checksums.txt")
      & gh @ghArgs
      if ($LASTEXITCODE -ne 0) { throw "gh release download failed" }
      # Separately, so a release without a signature gets the clear message below.
      $ghArgs = @("release", "download")
      if ($Version) { $ghArgs += $Version }
      $ghArgs += @("--repo", $Repo, "--dir", $dir, "--pattern", "checksums.txt.sig")
      $eap = $ErrorActionPreference; $ErrorActionPreference = "Continue"
      try { & gh @ghArgs *> $null } catch { }
      $ErrorActionPreference = $eap
    }
    else {
      Write-Host "downloading from GitHub Releases"
      $base = if ($Version) { "$GitHub/$Repo/releases/download/$Version" } else { "$GitHub/$Repo/releases/latest/download" }
      Get-FromUrl $base $dir
    }
  }

  # Served by a Branchwall server with agent releases (and no -From): that
  # server's copy, used only when GitHub fails.
  $fallback = ""
  if (-not $From -and $ServedBy -and $ServedDist -eq "1") {
    $fallback = "$ServedBy/api/v1/agent/download/" + $(if ($Version) { $Version } else { "latest" })
  }

  $D = New-AttemptDir "dl1"
  if ($From) {
    $base = $From.TrimEnd("/")
    Write-Host "downloading from $base"
    try { Get-FromUrl $base $D } catch { Fail "download from $base failed; not installing: $_" }
    $src = $base
  }
  else {
    $ghErr = $null
    try { Get-FromGitHub $D } catch { $ghErr = $_ }
    if (-not $ghErr) { $src = "GitHub Releases" }
    elseif ($fallback) {
      Write-Host "GitHub could not be reached or had no usable release ($ghErr), so this installs the copy on the Branchwall server that served this script, $ServedBy. It gets the same checks: SHA-256, the release signature and the version." -ForegroundColor Yellow
      if ($fallback -match '^http://') {
        Write-Host "warning: $ServedBy is plain http: anyone on the way can see and change the download. The release signature is still checked, so a changed binary is refused." -ForegroundColor Yellow
      }
      $D = New-AttemptDir "dl2"
      Write-Host "downloading from $fallback"
      try { Get-FromUrl $fallback $D } catch { Fail "download from $ServedBy failed too; not installing: $_" }
      $src = $ServedBy
    }
    else {
      Fail "download from GitHub failed ($ghErr). Check the network and the version (-Version), or use -From <url> to download from your Branchwall server. A private fork needs `$env:GH_TOKEN (a token that can read it) or 'gh auth login'."
    }
  }
  $BinTmp = Join-Path $D $Asset
  $SumTmp = Join-Path $D "checksums.txt"
  $SigTmp = Join-Path $D "checksums.txt.sig"

  # ---------------------------------------------------------------- verify
  $want = $null
  foreach ($line in Get-Content $SumTmp) {
    $parts = $line.Trim() -split "\s+", 2
    if ($parts.Count -eq 2 -and $parts[1].TrimStart("*") -eq $Asset) { $want = $parts[0].ToLowerInvariant(); break }
  }
  if (-not $want) { Fail "checksums.txt has no entry for $Asset" }
  $got = (Get-FileHash -Algorithm SHA256 -Path $BinTmp).Hash.ToLowerInvariant()
  if ($want -ne $got) { Fail "checksum mismatch for $Asset (want $want, got $got); not installing" }
  Write-Host "checksum ok"

  # ---------------------------------------------------------------- signature
  # Run openssl with arguments; true if it exits 0. Native stderr must not
  # become a terminating error under Windows PowerShell.
  function Invoke-OpenSsl($exe, [string[]]$opensslArgs) {
    $eap = $ErrorActionPreference; $ErrorActionPreference = "Continue"
    try { & $exe @opensslArgs *> $null; return ($LASTEXITCODE -eq 0) } catch { return $false }
    finally { $ErrorActionPreference = $eap }
  }
  # An Ed25519 public key in PEM: a fixed 12-byte DER prefix (16 base64
  # characters, so the strings join) and the 32-byte key.
  function Write-Pem($path, $keyB64) {
    [IO.File]::WriteAllText($path, "-----BEGIN PUBLIC KEY-----`nMCowBQYDK2VwAyEA$keyB64`n-----END PUBLIC KEY-----`n", [Text.Encoding]::ASCII)
  }
  # Can this openssl check Ed25519 over raw input? Tried on RFC 8032's test
  # vector 2 (message 0x72), so a failure on checksums.txt means a bad signature.
  function Test-OpenSsl($exe) {
    $pem = Join-Path $Tmp "probe.pem"; $msg = Join-Path $Tmp "probe.msg"; $sig = Join-Path $Tmp "probe.sig"
    Write-Pem $pem "PUAXw+hDiVqStwqnTRt+vJyYLM8uxJaMwM1V8Sr0Zgw="
    [IO.File]::WriteAllBytes($msg, [byte[]]@(0x72))
    [IO.File]::WriteAllBytes($sig, [Convert]::FromBase64String("kqAJqfDUyrhyDoILX2QlQKKye1QWUD+Ps3YiI+vbadoIWsHkPhWZbkWPNhPQ8R2MOHsurrQwKu6wDSkWErsMAA=="))
    return (Invoke-OpenSsl $exe @("pkeyutl", "-verify", "-pubin", "-inkey", $pem, "-rawin", "-in", $msg, "-sigfile", $sig))
  }
  $openssl = $null
  $candidates = @()
  $onPath = Get-Command openssl -ErrorAction SilentlyContinue | Select-Object -First 1
  if ($onPath) { $candidates += $onPath.Source }
  foreach ($root in @($env:ProgramFiles, ${env:ProgramFiles(x86)}, (Join-Path $env:LOCALAPPDATA "Programs"))) {
    if ($root) { $candidates += @((Join-Path $root "Git\usr\bin\openssl.exe"), (Join-Path $root "Git\mingw64\bin\openssl.exe")) }
  }
  foreach ($c in $candidates) {
    if ((Test-Path $c) -and (Test-OpenSsl $c)) { $openssl = $c; break }
  }

  if (Test-Path $SigTmp) {
    if ($openssl) {
      $pem = Join-Path $Tmp "release-key.pem"; $sigBin = Join-Path $Tmp "checksums.sig.bin"
      Write-Pem $pem $ReleaseKey
      try { [IO.File]::WriteAllBytes($sigBin, [Convert]::FromBase64String((Get-Content -Raw $SigTmp).Trim())) }
      catch { Fail "checksums.txt.sig is not valid base64; not installing" }
      if (-not (Invoke-OpenSsl $openssl @("pkeyutl", "-verify", "-pubin", "-inkey", $pem, "-rawin", "-in", $SumTmp, "-sigfile", $sigBin))) {
        Fail "SIGNATURE CHECK FAILED: checksums.txt is not signed by the Branchwall release key; not installing"
      }
      Write-Host "signature ok (checksums.txt is signed by the release key)"
    }
    elseif ($sigRequired) {
      Fail "cannot check checksums.txt.sig: no openssl.exe with Ed25519 support found. Install Git for Windows (it includes one) or OpenSSL 3 and run this again, or check the download by hand (docs/releasing.md) and pass -NoRequireSignature."
    }
    else { Write-Host "warning: signature NOT checked (no openssl.exe with Ed25519 support); SHA-256 only" -ForegroundColor Yellow }
  }
  elseif ($sigRequired) {
    Fail "the release has no checksums.txt.sig, and a signature is required. Pass -NoRequireSignature to install with the SHA-256 check only."
  }
  else { Write-Host "note: no checksums.txt.sig to check; SHA-256 only" }

  # The release checksums.txt names its version, under the signature.
  $signedVer = @(Get-Content $SumTmp | Where-Object { $_ -like "# version: *" } | ForEach-Object { $_.Substring(11).Trim() })
  if ($signedVer.Count -gt 1) { Fail "checksums.txt names more than one version; not installing" }
  $signedVer = if ($signedVer.Count -eq 1) { $signedVer[0] } else { "" }
  if ($Version -and ($signedVer.TrimStart("v") -ne $Version.TrimStart("v"))) {
    $have = if ($signedVer) { $signedVer } else { "no version" }
    Fail "asked for $Version, but checksums.txt is for $have; not installing"
  }
  Write-Host ("release: " + $(if ($signedVer) { $signedVer } else { "not named in checksums.txt" }) + " (from $src)")

  # ---------------------------------------------------------------- install
  New-Item -ItemType Directory -Force -Path $Dir | Out-Null
  $dest = Join-Path $Dir "branchwall-agent.exe"
  try { Move-Item -Force -Path $BinTmp -Destination $dest }
  catch { Fail "could not replace $dest (is branchwall-agent running? close its tray icon and retry): $_" }
  Write-Host "installed $dest"

  # PATH is left alone; commands for the agent use its full path.
  $agentCmd = "& `"$dest`""

  if ($Code) {
    Write-Host "joining $Server"
    $joinArgs = @("join", $Server, "--code", $Code)
    if ($ToolArg) { $joinArgs += @("--tool", $ToolArg) }
    & $dest @joinArgs
    if ($LASTEXITCODE -ne 0) { Fail "the agent is installed, but join failed (see above). Get a new code from the settings page and run: $agentCmd join $Server --code <code>$ToolFlag" }
  } else {
    Write-Host ""
    Write-Host "Next, connect this machine (get a token from the settings page, People):"
    Write-Host ""
    Write-Host "  $agentCmd join $Server --token $Token$ToolFlag" -ForegroundColor Yellow
    Write-Host ""
  }
  Write-Host "Check it with: $agentCmd status"
  Write-Host "To remove it later: $agentCmd leave, then delete $dest (or run this script with -Uninstall)."
}
finally {
  Remove-Item -Recurse -Force -Path $Tmp -ErrorAction SilentlyContinue
}
