# remove-policy: delete exactly the values apply-policy wrote, for opt-out,
# rollback, or handing Windows Update over to Intune.
if ($P.action -ne 'remove-policy') { throw 'wrong action for this script' }

$removed = 0
$kept = New-Object System.Collections.ArrayList
$touched = New-Object System.Collections.ArrayList
foreach ($f in (Get-Managed)) {
  $cur = Get-Val $f[0] $f[1]
  if ($null -eq $cur) { continue }
  if ($cur -eq $f[3]) {
    Remove-ItemProperty -Path ('HKLM:\' + $f[0]) -Name $f[1] -Force
    [void]$touched.Add($f[0])
    $removed++
  } else {
    [void]$kept.Add($f[1] + ' was changed by something else; left in place')
  }
}
if ($touched.Count -gt 0) { Remove-EmptyKeys $touched }
if (Test-Path $StateKey) { Remove-Item -Path $StateKey -Recurse -Force }
Remove-EmptyKeys @('SOFTWARE\Policies\Google', 'SOFTWARE\Ledo')

$R.ok = $true
$R.removed = $removed
$R.kept = $kept
Add-State
Out-Result 0
