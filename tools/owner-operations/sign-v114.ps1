param(
 [int]$VersionCode = 115,
 [Parameter(Mandatory)][string]$Unsigned,
 [Parameter(Mandatory)][string]$Output
)
Set-StrictMode -Version 2.0
$ErrorActionPreference='Stop'
foreach ($name in @('Microsoft.PowerShell.Management','Microsoft.PowerShell.Utility')) {
  Import-Module -Name ([IO.Path]::Combine($PSHOME,'Modules',$name,($name+'.psd1'))) -ErrorAction Stop
}
if(!(Test-Path -LiteralPath $Unsigned -PathType Leaf)){throw 'Unsigned APK tidak ditemukan'}
if(Test-Path -LiteralPath $Output){throw 'Output sudah ada; jangan menimpa'}
$expectedSigner='0b7cd53ecccf7901d276776739d13e715ccb474b0777a1191baf5055acee00d7'
$java=Join-Path $env:LOCALAPPDATA 'facelink-toolchain\jdk\jdk-17.0.20.1+1\bin\java.exe'
$tools=Join-Path $env:LOCALAPPDATA 'Android\Sdk\build-tools\37.0.0'
$jar=Join-Path $tools 'lib\apksigner.jar'
$keystore=Join-Path $env:LOCALAPPDATA 'FaceLinkAI\SigningPrivate\ai.facelink.app\facelink-release.p12'
foreach($p in @($java,$jar,$keystore)){ if(!(Test-Path -LiteralPath $p -PathType Leaf)){throw "Prasyarat signing hilang: $p"} }
$hash=(Get-FileHash -LiteralPath $Unsigned -Algorithm SHA256).Hash.ToLowerInvariant()
Write-Output "Unsigned SHA256 $hash"

Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
$form=[Windows.Forms.Form]::new()
$form.Text='FaceLink AI v114 - Signing lokal'
$form.Size=[Drawing.Size]::new(520,210)
$form.StartPosition='CenterScreen'
$form.TopMost=$true
$hint=[Windows.Forms.Label]::new(); $hint.Text='Masukkan password release keystore. Hanya di memori.'; $hint.SetBounds(20,18,470,24)
$field=[Windows.Forms.TextBox]::new(); $field.UseSystemPasswordChar=$true; $field.SetBounds(20,50,465,25)
$ok=[Windows.Forms.Button]::new(); $ok.Text='Tandatangani APK v114'; $ok.SetBounds(20,92,190,30); $ok.DialogResult=[Windows.Forms.DialogResult]::OK
$cancel=[Windows.Forms.Button]::new(); $cancel.Text='Batal'; $cancel.SetBounds(225,92,100,30); $cancel.DialogResult=[Windows.Forms.DialogResult]::Cancel
$form.Controls.AddRange(@($hint,$field,$ok,$cancel)); $form.AcceptButton=$ok; $form.CancelButton=$cancel
try{
  if($form.ShowDialog() -ne [Windows.Forms.DialogResult]::OK -or $field.TextLength -eq 0){throw 'Signing dibatalkan'}
  $secure=[Security.SecureString]::new(); foreach($c in $field.Text.ToCharArray()){$secure.AppendChar($c)}; $secure.MakeReadOnly()
} finally { $field.Clear(); $form.Dispose() }
$buffer=[IntPtr]::Zero; $bytes=$null; $chars=$null; $signer=$null
$pending="$Output.$([Guid]::NewGuid().ToString('N')).tmp"
try{
  $buffer=[Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure)
  $chars=New-Object 'char[]' $secure.Length
  for($i=0;$i -lt $chars.Length;$i++){ $chars[$i]=[char]([int][Runtime.InteropServices.Marshal]::ReadInt16($buffer,2*$i) -band 0xffff) }
  $bytes=[Text.Encoding]::UTF8.GetBytes($chars)
  $psi=[Diagnostics.ProcessStartInfo]::new()
  $psi.FileName=$java; $psi.UseShellExecute=$false; $psi.RedirectStandardInput=$true
  $psi.RedirectStandardOutput=$true; $psi.RedirectStandardError=$true; $psi.CreateNoWindow=$true
  $args=@('-Dfile.encoding=UTF-8','-jar',$jar,'sign','--ks',$keystore,'--ks-key-alias','facelink-release',
    '--ks-pass','stdin','--key-pass','stdin','--pass-encoding','UTF-8','--out',$pending,$Unsigned)
  $psi.Arguments=($args | ForEach-Object {'"'+$_+'"'}) -join ' '
  $signer=[Diagnostics.Process]::Start($psi)
  $out=$signer.StandardOutput.ReadToEndAsync(); $err=$signer.StandardError.ReadToEndAsync()
  $writer=$signer.StandardInput
  try{ for($i=0;$i -lt 2;$i++){ $writer.BaseStream.Write($bytes,0,$bytes.Length); $writer.BaseStream.WriteByte(10) } }
  finally{ $writer.BaseStream.Dispose() }
  $signer.WaitForExit()
  [void]$out.GetAwaiter().GetResult(); [void]$err.GetAwaiter().GetResult()
  if($signer.ExitCode -ne 0 -or !(Test-Path -LiteralPath $pending)){throw 'apksigner gagal; periksa password'}
  $certOut = & $java -jar $jar verify --print-certs $pending 2>&1 | Out-String
  $m=[regex]::Match($certOut,'Signer: certificate SHA-256 digest:\s*([0-9a-fA-F]+)')
  if(!$m.Success -or $m.Groups[1].Value.ToLowerInvariant() -ne $expectedSigner){throw 'SIGNER_MISMATCH'}
  [IO.File]::Move($pending,$Output)
  $signed=(Get-FileHash -LiteralPath $Output -Algorithm SHA256).Hash.ToLowerInvariant()
  @{path=$Output;unsigned_sha256=$hash;sha256=$signed;signer_sha256=$expectedSigner;versionCode=$VersionCode} |
    ConvertTo-Json | Set-Content -LiteralPath ($Output + '.record.json') -Encoding utf8
  Write-Output "SIGNED $Output"
  Write-Output "SHA256 $signed"
  Write-Output "SIGNER $expectedSigner"
} finally {
  if($bytes){[Array]::Clear($bytes,0,$bytes.Length)}
  if($chars){[Array]::Clear($chars,0,$chars.Length)}
  if($buffer -ne [IntPtr]::Zero){[Runtime.InteropServices.Marshal]::ZeroFreeBSTR($buffer)}
  if($secure){$secure.Dispose()}
  if($signer){try{ if(!$signer.HasExited){$signer.Kill();$signer.WaitForExit()} } finally {$signer.Dispose()}}
  if(Test-Path -LiteralPath $pending){Remove-Item -LiteralPath $pending}
}
