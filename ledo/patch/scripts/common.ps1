# Ledo patch action, rendered by the Fleet server (ledo/patch).
# The JSON below is generated and validated server-side. Do not edit on the host.
$ErrorActionPreference = 'Stop'
$P = ConvertFrom-Json @'
__LEDO_PARAMS__
'@
$R = [ordered]@{ action = $P.action; ok = $false }

function Get-Ascii([string]$s, [int]$Max = 200) {
  if ($null -eq $s) { return '' }
  $t = ($s -replace '[^\x20-\x7E]', '?').Trim()
  if ($t.Length -gt $Max) { $t = $t.Substring(0, $Max) }
  $t
}

function Out-Result([int]$Code) {
  Write-Output ('LEDOPATCH:' + (ConvertTo-Json -InputObject $R -Compress -Depth 6))
  exit $Code
}

trap {
  $R.ok = $false
  $R.error = Get-Ascii $_.Exception.Message 500
  Out-Result 1
}

function Format-Utc($d) {
  if ($d -is [datetime] -and $d.Year -gt 2000) { return $d.ToString('yyyy-MM-ddTHH:mm:ssZ') }
  ''
}

function Test-RebootPending {
  (Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired') -or
  (Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\RebootPending')
}

function Find-Winget {
  $dirs = Get-ChildItem -Path (Join-Path $env:ProgramFiles 'WindowsApps') -Filter 'Microsoft.DesktopAppInstaller_*__8wekyb3d8bbwe' -Directory -ErrorAction SilentlyContinue |
    Where-Object { Test-Path (Join-Path $_.FullName 'winget.exe') } |
    Sort-Object -Descending { try { [version](($_.Name -split '_')[1]) } catch { [version]'0.0' } }
  if ($dirs) { return (Join-Path @($dirs)[0].FullName 'winget.exe') }
  $null
}

function Add-State {
  $cv = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion'
  $R.os = [ordered]@{ build = [int]$cv.CurrentBuild; ubr = [int]$cv.UBR; display_version = (Get-Ascii $cv.DisplayVersion 20) }
  $R.pending_reboot = [bool](Test-RebootPending)
  try {
    $au = (New-Object -ComObject Microsoft.Update.AutoUpdate).Results
    $R.last_install_success = Format-Utc $au.LastInstallationSuccessDate
    $R.last_search_success = Format-Utc $au.LastSearchSuccessDate
  } catch { }
  $R.winget = [bool](Find-Winget)
}

