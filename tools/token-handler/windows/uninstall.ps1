# kadai-bot: moodlemobile:// の登録を消す（Windows 用）
#   powershell -ExecutionPolicy Bypass -File .\uninstall.ps1
$key = 'HKCU:\Software\Classes\moodlemobile'
if (Test-Path $key) { Remove-Item -Recurse -Force $key; Write-Host '登録を消しました。' } else { Write-Host '登録はありません。' }
$dir = Join-Path $env:LOCALAPPDATA 'kadai-bot'
if (Test-Path $dir) { Remove-Item -Recurse -Force $dir }
