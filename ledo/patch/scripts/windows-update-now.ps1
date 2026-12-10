# windows-update-now: search, download and install software updates through
# the Windows Update Agent API. $P.reboot is 'later' (Windows restarts by its
# own schedule and deadline) or 'now' (restart in 5 minutes if needed).
if ($P.action -ne 'windows-update-now') { throw 'wrong action for this script' }
if ($P.reboot -ne 'later' -and $P.reboot -ne 'now') { throw 'reboot must be later or now' }

$codes = @{ 0 = 'not_started'; 1 = 'in_progress'; 2 = 'succeeded'; 3 = 'succeeded_with_errors'; 4 = 'failed'; 5 = 'aborted' }
$session = New-Object -ComObject Microsoft.Update.Session
$session.ClientApplicationID = 'Ledo patch'
$found = $session.CreateUpdateSearcher().Search("IsInstalled=0 and IsHidden=0 and Type='Software' and BrowseOnly=0")

$list = New-Object System.Collections.ArrayList
$todo = New-Object -ComObject Microsoft.Update.UpdateColl
foreach ($u in $found.Updates) {
  if ($u.InstallationBehavior.CanRequestUserInput) {
    [void]$list.Add([ordered]@{ title = (Get-Ascii $u.Title 120); result = 'skipped_interactive' })
    continue
  }
  if (-not $u.EulaAccepted) { $u.AcceptEula() }
  [void]$todo.Add($u)
}

$installed = 0
$failed = 0
$R.reboot_required = $false
if ($todo.Count -gt 0) {
  $dl = $session.CreateUpdateDownloader()
  $dl.Updates = $todo
  [void]$dl.Download()
  $ready = New-Object -ComObject Microsoft.Update.UpdateColl
  foreach ($u in $todo) {
    if ($u.IsDownloaded) { [void]$ready.Add($u) }
    else { $failed++; [void]$list.Add([ordered]@{ title = (Get-Ascii $u.Title 120); result = 'download_failed' }) }
  }
  if ($ready.Count -gt 0) {
    $inst = $session.CreateUpdateInstaller()
    $inst.Updates = $ready
    $res = $inst.Install()
    for ($i = 0; $i -lt $ready.Count; $i++) {
      $u = $ready.Item($i)
      $ur = $res.GetUpdateResult($i)
      $kb = ''
      if ($u.KBArticleIDs.Count -gt 0) { $kb = 'KB' + $u.KBArticleIDs.Item(0) }
      if ($ur.ResultCode -eq 2 -or $ur.ResultCode -eq 3) { $installed++ } else { $failed++ }
      [void]$list.Add([ordered]@{ title = (Get-Ascii $u.Title 120); kb = $kb; result = $codes[[int]$ur.ResultCode]; hresult = ('0x{0:X8}' -f $ur.HResult) })
    }
    $R.reboot_required = [bool]$res.RebootRequired
  }
}

$R.found = $found.Updates.Count
$R.installed = $installed
$R.failed = $failed
$R.updates = $list
$R.reboot_scheduled = $false
if ($P.reboot -eq 'now' -and ($R.reboot_required -or (Test-RebootPending))) {
  & shutdown.exe /r /t 300 /d p:2:17 /c 'IT installed Windows updates. This computer restarts in 5 minutes. Save your work.'
  $R.reboot_scheduled = ($LASTEXITCODE -eq 0)
}
$R.ok = ($failed -eq 0)
Add-State
if ($R.ok) { Out-Result 0 }
Out-Result 1
