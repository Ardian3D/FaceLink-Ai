param([Parameter(Mandatory)][string]$Run)
$ErrorActionPreference='Stop'
$path=(Get-Item -LiteralPath $Run).FullName
$root=Join-Path $env:LOCALAPPDATA 'FaceLinkAI\DemoRuntime'
if((Split-Path $path) -ne $root -or (Split-Path $path -Leaf) -cnotmatch '^DEPLOY03-\d{8}-[A-Z0-9]+$'){throw 'Unexpected isolated runtime location'}
$sid=[Security.Principal.WindowsIdentity]::GetCurrent().User
function Protect([string]$dir){
 $folder=Get-Item -LiteralPath $dir
 if(!$folder.PSIsContainer -or $folder.Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'Unexpected runtime directory'}
 $current=Get-Acl -LiteralPath $dir
 if($current.GetOwner([Security.Principal.SecurityIdentifier]) -ne $sid){throw 'Current user must own the isolated runtime directory'}
 $a=New-Object Security.AccessControl.DirectorySecurity
 $a.SetAccessRuleProtection($true,$false)
 $a.SetAccessRule((New-Object Security.AccessControl.FileSystemAccessRule($sid,'FullControl','ContainerInherit,ObjectInherit','None','Allow')))
 if($PSVersionTable.PSEdition -eq "Desktop"){$folder.SetAccessControl($a)}else{[IO.FileSystemAclExtensions]::SetAccessControl($folder,$a)}
}
Protect $path
$approval=Join-Path $path 'approval'
if(!(Test-Path -LiteralPath $approval)){New-Item -ItemType Directory -Path $approval | Out-Null}
if(@(Get-ChildItem -Force -LiteralPath $approval).Count){throw 'Approval directory not empty'}
Protect $approval
foreach($sub in @('data','key-root')){
 $p=Join-Path $path $sub
 if(Test-Path -LiteralPath $p){Protect $p}
}
Write-Output 'RUNTIME_ACL_PROTECTED'
