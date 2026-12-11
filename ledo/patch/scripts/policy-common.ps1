# Registry policy helpers, for apply-policy and remove-policy only.
# These four keys are the only ones either action touches.
$Keys = @{
  wu     = 'SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate'
  au     = 'SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate\AU'
  edge   = 'SOFTWARE\Policies\Microsoft\Edge'
  chrome = 'SOFTWARE\Policies\Google\Chrome'
}
$StateKey = 'HKLM:\SOFTWARE\Ledo\Patch'

function Get-Val([string]$Key, [string]$Name) {
  $path = 'HKLM:\' + $Key
  if (-not (Test-Path $path)) { return $null }
  $item = Get-Item $path
  if ($item.GetValueNames() -notcontains $Name) { return $null }
  [string]$item.GetValue($Name, $null, 'DoNotExpandEnvironmentNames')
}

# Values apply-policy wrote, as "key<TAB>name<TAB>type<TAB>data". Entries for
# any other key are ignored, so a tampered list cannot point us elsewhere.
function Get-Managed {
  $list = New-Object System.Collections.ArrayList
  if (Test-Path $StateKey) {
    foreach ($m in @((Get-Item $StateKey).GetValue('Managed', @()))) {
      $f = $m -split "`t", 4
      if ($f.Count -eq 4 -and $Keys.Values -contains $f[0]) { [void]$list.Add($f) }
    }
  }
  , $list
}

function Remove-EmptyKeys([string[]]$Paths) {
  foreach ($k in ($Paths | Select-Object -Unique | Sort-Object -Descending { $_.Length })) {
    $path = 'HKLM:\' + $k
    if ((Test-Path $path) -and -not (Get-Item $path).GetValueNames() -and -not (Get-ChildItem $path)) {
      Remove-Item -Path $path -Force
    }
  }
}

