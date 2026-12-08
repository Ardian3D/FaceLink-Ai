param([string]$Runtime)
$ErrorActionPreference='Stop'
$identity=[Security.Principal.WindowsIdentity]::GetCurrent()
if(!(New-Object Security.Principal.WindowsPrincipal($identity)).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)){throw 'Inspeksi baca-saja ini memerlukan PowerShell elevasi. Tidak ada perubahan global.'}
if(!$Runtime){
 $pointer=Join-Path $env:LOCALAPPDATA 'FaceLinkAI\DemoRuntime\active-scope.txt'
 if(!(Test-Path -LiteralPath $pointer)){throw 'Scope aktif belum ada'}
 $Runtime=(Get-Content -LiteralPath $pointer -Raw).Trim()
}
$dir=(Get-Item -LiteralPath $Runtime).FullName
$drive=Split-Path $dir -Qualifier
if((Get-Item -LiteralPath $dir).Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'Runtime tidak boleh berupa reparse point'}
$out=[ordered]@{ runtime_path=$dir; volume=$drive; vss_query_ok=$false; restore_query_ok=$false; wbadmin_query_ok=$false; global_changes=$false; backup_exclusion_confirmed=$false }
try {
 $volume=Get-CimInstance -ClassName Win32_Volume -Filter "DriveLetter='$drive'"
 $all=@(Get-CimInstance -ClassName Win32_ShadowCopy)
 $out.vss_query_ok=$true
 $out.volume_shadow_count=@($all | Where-Object {$_.VolumeName -eq $volume.DeviceID}).Count
} catch {$out.vss_error=$_.CategoryInfo.Reason}
try {
 $restore=@(Get-CimInstance -Namespace root/default -ClassName SystemRestore)
 $out.restore_query_ok=$true
 $out.restore_point_count=$restore.Count
} catch {$out.restore_error=$_.CategoryInfo.Reason}
try {
 $wb=Join-Path $env:SystemRoot 'System32\wbadmin.exe'
 if(Test-Path -LiteralPath $wb){
  $text=(& $wb get versions 2>&1) -join [Environment]::NewLine
  $out.wbadmin_exit_code=$LASTEXITCODE
  $out.wbadmin_query_ok=$LASTEXITCODE -eq 0
  $out.wbadmin_no_backups_reported=$text -match 'no backups? (were|was|can be) found'
 }
} catch {$out.wbadmin_error=$_.CategoryInfo.Reason}
try {
 $out.scheduled_candidates=@(Get-ScheduledTask | Where-Object {
  $_.TaskPath -match 'FileHistory|WindowsBackup|AppListBackup|CloudRestore' -or
  $_.TaskName -match 'Backup|ShadowCopy|Veeam|Acronis|Macrium|Backblaze|Restic|Kopia'
 } | ForEach-Object {[ordered]@{name=$_.TaskName;path=$_.TaskPath;state=[string]$_.State}})
 $out.online_backup_services=@(Get-CimInstance Win32_Service | Where-Object {
  $_.Name -match 'Veeam|Acronis|Macrium|Backblaze|Carbonite|CrashPlan|Syncthing'
 } | ForEach-Object {$_.Name})
 $out.file_history_config_present=Test-Path -LiteralPath (Join-Path $env:LOCALAPPDATA 'Microsoft\Windows\FileHistory\Configuration')
} catch {$out.inventory_error=$_.CategoryInfo.Reason}
$out | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath (Join-Path $dir 'backup-vss-inventory.json') -Encoding utf8
$out | ConvertTo-Json -Depth 5
