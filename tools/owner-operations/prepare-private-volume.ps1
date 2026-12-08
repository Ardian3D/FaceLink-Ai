param(
 [Parameter(Mandatory)][string]$ConfirmPlan,
 [int]$SizeGB = 20
)
$ErrorActionPreference='Stop'
if($ConfirmPlan -ne 'CREATE-ISOLATED-PRIVATE-VOLUME'){throw 'Jalankan dengan -ConfirmPlan CREATE-ISOLATED-PRIVATE-VOLUME setelah membaca rencana.'}
$identity=[Security.Principal.WindowsIdentity]::GetCurrent()
if(!(New-Object Security.Principal.WindowsPrincipal($identity)).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)){throw 'Operasi partisi memerlukan PowerShell elevasi.'}
if($SizeGB -lt 8 -or $SizeGB -gt 100){throw 'Ukuran harus 8-100 GB.'}

$disk=Get-Disk | Where-Object {$_.PartitionStyle -eq 'GPT' -and $_.OperationalStatus -eq 'Online'}
if(@($disk).Count -ne 1){throw 'Harus tepat satu disk GPT online.'}
$disk=$disk[0]
$part=Get-Partition -DriveLetter C
$supported=Get-PartitionSupportedSize -DriveLetter C
$needed=$SizeGB*1GB
if(($part.Size-$supported.SizeMin) -lt ($needed+2GB)){throw 'Ruang shrink tidak cukup; hentikan tanpa perubahan.'}
if(Get-Partition -DiskNumber $disk.Number | Where-Object {$_.Type -eq 'Basic' -and $_.DriveLetter -and $_.DriveLetter -ne 'C'}){throw 'Sudah ada partisi data lain; hentikan dan tinjau manual.'}

$free=@('D','E','F','G') | Where-Object {!(Get-Volume -DriveLetter $_ -ErrorAction SilentlyContinue)} | Select-Object -First 1
if(!$free){throw 'Tidak ada huruf drive bebas.'}

Write-Output ("RENCANA: shrink C: sebesar {0} GB lalu buat {1}: NTFS FACELINK-PRIVATE" -f $SizeGB,$free)
Resize-Partition -DriveLetter C -Size ($part.Size-$needed)
Start-Sleep -Seconds 2
$new=New-Partition -DiskNumber $disk.Number -UseMaximumSize -DriveLetter $free
Format-Volume -Partition $new -FileSystem NTFS -NewFileSystemLabel 'FACELINK-PRIVATE' -Confirm:$false | Out-Null
Start-Sleep -Seconds 2

$volume=Get-Volume -DriveLetter $free
if(!$volume -or $volume.FileSystem -ne 'NTFS'){throw 'Volume baru tidak siap.'}
$root=$free+':\'
$private=Join-Path $root 'FaceLinkPilot'
New-Item -ItemType Directory -Path $private | Out-Null

function Protect([string]$dir){
 $folder=Get-Item -LiteralPath $dir
 $sid=[Security.Principal.WindowsIdentity]::GetCurrent().User
 $acl=New-Object Security.AccessControl.DirectorySecurity
 $acl.SetAccessRuleProtection($true,$false)
 $acl.SetAccessRule((New-Object Security.AccessControl.FileSystemAccessRule($sid,'FullControl','ContainerInherit,ObjectInherit','None','Allow')))
 if($PSVersionTable.PSEdition -eq 'Desktop'){$folder.SetAccessControl($acl)}else{[IO.FileSystemAclExtensions]::SetAccessControl($folder,$acl)}
}
Protect $private
Protect $root

# Verifikasi nyata: tidak ada shadow copy, restore point, atau backup terjadwal untuk volume baru.
$device=(Get-CimInstance Win32_Volume -Filter ("DriveLetter='{0}'" -f $free)).DeviceID
$shadows=@(Get-CimInstance Win32_ShadowCopy | Where-Object {$_.VolumeName -eq $device})
$restoreForVolume=@()
try {
 $sr=Get-CimInstance -Namespace root/default -ClassName SystemRestore -ErrorAction Stop
 $restoreForVolume=@($sr | Where-Object {$_.VolumeName -eq $device})
} catch {}
$fileHistory=Test-Path -LiteralPath (Join-Path $env:LOCALAPPDATA 'Microsoft\Windows\FileHistory\Configuration')
$wb=Join-Path $env:SystemRoot 'System32\wbadmin.exe'
$wbText=((& $wb get versions 2>&1) -join "`n")
$vss=Join-Path $env:SystemRoot 'System32\vssadmin.exe'
$storageText=((& $vss list shadowstorage 2>&1) -join "`n")
$association=$storageText -match [regex]::Escape(($free+':'))

$out=[ordered]@{
 created_utc=(Get-Date).ToUniversalTime().ToString('o')
 volume=$free
 label=$volume.FileSystemLabel
 size_bytes=($volume.Size)
 shadow_copy_count=$shadows.Count
 restore_point_count=$restoreForVolume.Count
 file_history_configured=$fileHistory
 wbadmin_no_backups=($wbText -match 'no backups? (were|was|can be) found')
 vss_shadowstorage_association_for_volume=$association
 global_changes='PARTITION_LAYOUT_ONLY; Windows protection not disabled'
 backup_exclusion_confirmed=($shadows.Count -eq 0 -and $restoreForVolume.Count -eq 0 -and !$association -and !$fileHistory)
}
$json=Join-Path $private 'storage-verification.json'
$out | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath $json -Encoding utf8
Write-Output ("VERIFIED volume {0}: shadows={1} restore={2} vss_assoc={3} file_history={4} exclusion={5}" -f $free,$shadows.Count,$restoreForVolume.Count,$association,$fileHistory,$out.backup_exclusion_confirmed)
Write-Output ("Path privat: {0}" -f $private)
if(!$out.backup_exclusion_confirmed){throw 'Pengecualian backup/VSS belum terbukti; jangan gunakan volume ini untuk data biometrik.'}
