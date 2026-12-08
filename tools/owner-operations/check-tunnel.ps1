param([string]$Hostname = "api.facelink.online")
$ErrorActionPreference='Stop'
if(!(Get-Command cloudflared -ErrorAction SilentlyContinue) -and !(Test-Path 'C:\Program Files (x86)\cloudflared\cloudflared.exe')){throw 'cloudflared tidak ditemukan'}
$svc=Get-Service cloudflared -ErrorAction SilentlyContinue
if(!$svc){throw 'Service cloudflared tidak ada. Tunnel harus sudah dibuat Owner; skrip ini tidak membuat tunnel baru.'}
$svc | Select-Object Name,Status,StartType | Format-List
$svcInfo=Get-CimInstance Win32_Service -Filter "Name='cloudflared'"
Write-Output ("Service command: " + $svcInfo.PathName)
Write-Output ''
Write-Output 'KONFIGURASI ROUTE DI DASHBOARD CLOUDFLARE (Published Application):'
Write-Output ("  Hostname     : " + $Hostname)
Write-Output '  Service type : HTTPS'
Write-Output '  Service URL  : https://127.0.0.1:8846'
Write-Output '  TLS origin   : No TLS Verify (origin loopback memakai CA FaceLink)'
Write-Output ''
try {
  $u="https://$Hostname/api/v1/healthz"
  $r=Invoke-WebRequest -Uri $u -TimeoutSec 5 -UseBasicParsing
  Write-Output ("PUBLIC_HEALTH HTTP " + [int]$r.StatusCode)
} catch {
  Write-Output ('PUBLIC_HEALTH belum aktif: ' + $_.Exception.Message)
}
