# winget-upgrade: upgrade allowlisted apps that are installed machine-wide.
# Per app: skip if not installed or current; skip while in use unless forced;
# download, check the installer's Authenticode signer, then upgrade to that
# same version (winget pins the installer's SHA-256 in the manifest).
if ($P.action -ne 'winget-upgrade') { throw 'wrong action for this script' }
$wg = Find-Winget
if (-not $wg) { throw 'winget (App Installer) is not installed on this PC' }

$NoMatch = -1978335212       # 0x8A150014: no installed package matches
$NotApplicable = -1978335189 # 0x8A15002B: no applicable upgrade (e.g. per-user install)
$base = @('--exact', '--source', 'winget', '--accept-source-agreements', '--disable-interactivity')
$dlRoot = Join-Path $env:ProgramData 'Ledo\Patch\download'

function Invoke-Winget([string[]]$Arguments) {
  $out = & $wg @Arguments 2>&1 | Out-String
  @{ code = $LASTEXITCODE; out = $out }
}
function Format-Code([int]$c) { '0x{0:X8}' -f $c }

$apps = New-Object System.Collections.ArrayList
$failed = 0
foreach ($a in @($P.apps)) {
  $row = [ordered]@{ id = [string]$a.id; status = 'failed' }
  $dir = Join-Path $dlRoot ([string]$a.id)
  try {
    $x = Invoke-Winget (@('list', '--id', $a.id) + $base)
    if ($x.code -eq $NoMatch) { $row.status = 'not_installed'; continue }
    if ($x.code -ne 0) { $row.detail = 'winget list ' + (Format-Code $x.code); continue }

    $x = Invoke-Winget (@('list', '--id', $a.id, '--upgrade-available') + $base)
    if ($x.code -eq $NoMatch -or ($x.code -eq 0 -and $x.out -notmatch [regex]::Escape([string]$a.id))) { $row.status = 'current'; continue }
    if ($x.code -ne 0) { $row.detail = 'winget list ' + (Format-Code $x.code); continue }

    $busy = @(@($a.processes) | Where-Object { $_ -and (Get-Process -Name $_ -ErrorAction SilentlyContinue) })
    if ($busy.Count -gt 0 -and -not $a.force) { $row.status = 'skipped_running'; $row.detail = ($busy -join ','); continue }

    if (Test-Path $dir) { Remove-Item -Path $dir -Recurse -Force }
    $x = Invoke-Winget (@('download', '--id', $a.id, '--download-directory', $dir, '--scope', 'machine', '--accept-package-agreements') + $base)
    if ($x.code -ne 0) { $row.detail = 'winget download ' + (Format-Code $x.code); continue }
    $manifest = Get-ChildItem -Path $dir -Filter '*.yaml' -File | Select-Object -First 1
    $installer = Get-ChildItem -Path $dir -File | Where-Object { $_.Extension -ne '.yaml' } | Select-Object -First 1
    if (-not $manifest -or -not $installer) { $row.detail = 'download incomplete'; continue }
    $m = Select-String -Path $manifest.FullName -Pattern '^PackageVersion:\s*(\S+)' | Select-Object -First 1
    if (-not $m) { $row.detail = 'no PackageVersion in manifest'; continue }
    $version = $m.Matches[0].Groups[1].Value.Trim([char]39, [char]34)
    $row.version = Get-Ascii $version 64

    if ($a.signer -ne 'none') {
      $sig = Get-AuthenticodeSignature -FilePath $installer.FullName
      $subject = ''
      if ($sig.SignerCertificate) { $subject = $sig.SignerCertificate.Subject }
      if ($sig.Status -ne 'Valid' -or $subject -notlike ('*' + $a.signer + '*')) {
        $row.status = 'refused_signer'
        $row.detail = Get-Ascii ([string]$sig.Status + ': ' + $subject) 200
        continue
      }
    }

    $x = Invoke-Winget (@('upgrade', '--id', $a.id, '--version', $version, '--silent', '--scope', 'machine', '--accept-package-agreements') + $base)
    if ($x.code -eq 0) { $row.status = 'upgraded' }
    elseif ($x.code -eq $NotApplicable) { $row.status = 'skipped_scope'; $row.detail = 'no machine-wide upgrade applies (installed per user?)' }
    else { $row.detail = 'winget upgrade ' + (Format-Code $x.code) }
  } catch {
    $row.detail = Get-Ascii $_.Exception.Message 200
  } finally {
    if ($row.status -eq 'failed') { $failed++ }
    [void]$apps.Add($row)
    if (Test-Path $dir) { Remove-Item -Path $dir -Recurse -Force -ErrorAction SilentlyContinue }
  }
}

$R.apps = $apps
$R.ok = ($failed -eq 0)
Add-State
if ($R.ok) { Out-Result 0 }
Out-Result 1
