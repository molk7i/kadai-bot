# kadai-bot: moodlemobile:// を受け取るハンドラーを登録する（Windows 用）
# 実行: PowerShell で
#   powershell -ExecutionPolicy Bypass -File .\install.ps1
# 管理者権限は不要（今のユーザーにだけ登録する）。

$ErrorActionPreference = 'Stop'
$dir = Join-Path $env:LOCALAPPDATA 'kadai-bot'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
$handler = Join-Path $dir 'handler.ps1'
Copy-Item -Force (Join-Path $PSScriptRoot 'handler.ps1') $handler

$key = 'HKCU:\Software\Classes\moodlemobile'
if (Test-Path $key) {
    $old = (Get-Item "$key\shell\open\command" -ErrorAction SilentlyContinue).GetValue('')
    if ($old -and $old -notmatch 'kadai-bot') {
        Write-Warning "moodlemobile:// は別のアプリ（$old）に登録されています。上書きします（Moodle 公式アプリを使っている場合は、uninstall.ps1 で元に戻せません）。"
    }
}
New-Item -Force -Path $key | Out-Null
Set-ItemProperty -Path $key -Name '(default)' -Value 'URL:moodlemobile (kadai-bot)'
New-ItemProperty -Force -Path $key -Name 'URL Protocol' -Value '' | Out-Null
New-Item -Force -Path "$key\shell\open\command" | Out-Null
$cmd = "`"$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe`" -NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File `"$handler`" `"%1`""
Set-ItemProperty -Path "$key\shell\open\command" -Name '(default)' -Value $cmd

Write-Host '登録しました。' -ForegroundColor Green
Write-Host "  ハンドラー: $handler"
Write-Host ''
Write-Host '次に、サーバーへ鍵でログインできるか確かめます（パスワードを聞かれたら設定が必要です）:'
& ssh.exe -o BatchMode=yes -o ConnectTimeout=10 homeserver 'echo ok'
if ($LASTEXITCODE -eq 0) {
    Write-Host 'ssh homeserver: OK' -ForegroundColor Green
} else {
    Write-Warning 'ssh homeserver にパスワードなしで入れませんでした。鍵の設定（ssh-agent など）を確認してください。'
}
