# apply-policy: make the Windows Update and browser policy match $P.values.
# Exit 0 applied, 3 conflict (nothing changed), 1 error.
if ($P.action -ne 'apply-policy') { throw 'wrong action for this script' }

$desired = New-Object System.Collections.ArrayList
foreach ($v in @($P.values)) {
  if (-not $Keys.ContainsKey([string]$v.k)) { throw ('registry key not allowed: ' + $v.k) }
  if ($v.t -ne 'd' -and $v.t -ne 's') { throw ('unknown value type: ' + $v.t) }
  if ([string]$v.n -notmatch '^[A-Za-z][A-Za-z0-9]{0,63}$') { throw ('bad value name: ' + $v.n) }
  [void]$desired.Add([pscustomobject]@{ key = $Keys[[string]$v.k]; name = [string]$v.n; type = [string]$v.t; data = [string]$v.d })
}

$managed = @{}
foreach ($f in (Get-Managed)) { $managed[$f[0] + '|' + $f[1]] = $f }
$want = @{}
foreach ($d in $desired) { $want[$d.key + '|' + $d.name] = $true }

# Refuse to fight another policy source: WSUS, Group Policy, or someone
# editing a value this script owns.
$conflicts = New-Object System.Collections.ArrayList
if (Get-Val 'SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate' 'WUServer') {
  [void]$conflicts.Add('WUServer is set: this PC gets updates from WSUS')
}
foreach ($d in $desired) {
  $id = $d.key + '|' + $d.name
  $cur = Get-Val $d.key $d.name
  if ($null -eq $cur) { continue }
  if ($managed.ContainsKey($id)) {
    if ($cur -ne $managed[$id][3]) { [void]$conflicts.Add($d.name + ' was changed by something else') }
  } elseif ($cur -ne [string]$d.data) {
    [void]$conflicts.Add($d.name + ' is set by another policy')
  }
}
if ($conflicts.Count -gt 0) {
  $R.conflicts = $conflicts
  Add-State
  Out-Result 3
}

$changed = 0
$written = New-Object System.Collections.ArrayList
foreach ($d in $desired) {
  $path = 'HKLM:\' + $d.key
  if (-not (Test-Path $path)) { New-Item -Path $path -Force | Out-Null }
  if ((Get-Val $d.key $d.name) -ne [string]$d.data) {
    if ($d.type -eq 'd') {
      New-ItemProperty -Path $path -Name $d.name -PropertyType DWord -Value ([int]$d.data) -Force | Out-Null
    } else {
      New-ItemProperty -Path $path -Name $d.name -PropertyType String -Value ([string]$d.data) -Force | Out-Null
    }
    $changed++
  }
  [void]$written.Add((@($d.key, $d.name, $d.type, [string]$d.data) -join "`t"))
}

# Remove values this script set earlier that the policy no longer wants,
# unless something else has changed them since.
$removed = 0
$staleKeys = New-Object System.Collections.ArrayList
foreach ($id in @($managed.Keys)) {
  if ($want.ContainsKey($id)) { continue }
  $f = $managed[$id]
  if ((Get-Val $f[0] $f[1]) -eq $f[3]) {
    Remove-ItemProperty -Path ('HKLM:\' + $f[0]) -Name $f[1] -Force
    [void]$staleKeys.Add($f[0])
    $removed++
  }
}
if ($staleKeys.Count -gt 0) { Remove-EmptyKeys $staleKeys }

if (-not (Test-Path $StateKey)) { New-Item -Path $StateKey -Force | Out-Null }
New-ItemProperty -Path $StateKey -Name 'Managed' -PropertyType MultiString -Value ([string[]]$written) -Force | Out-Null
New-ItemProperty -Path $StateKey -Name 'PolicyHash' -PropertyType String -Value ([string]$P.hash) -Force | Out-Null

$R.ok = $true
$R.changed = $changed
$R.removed = $removed
$R.policy_hash = [string]$P.hash
Add-State
Out-Result 0
