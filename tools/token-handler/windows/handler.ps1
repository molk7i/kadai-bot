# kadai-bot: moodlemobile://token=… を受け取って、自宅サーバーに渡す（Windows 用）
# install.ps1 が %LOCALAPPDATA%\kadai-bot\ にコピーして、moodlemobile:// に登録する。
param([string]$Url)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Windows.Forms

$SshHost = 'homeserver'          # ssh の接続先（~/.ssh/config の Host 名）
$Remote  = 'cd ~/apps/kadai-bot && docker compose run --rm -T kadai-bot token --stdin --strict'
$LogDir  = Join-Path $env:LOCALAPPDATA 'kadai-bot'
$Log     = Join-Path $LogDir 'token-handler.log'

function Write-Log([string]$msg) {
    New-Item -ItemType Directory -Force -Path $LogDir | Out-Null
    Add-Content -Path $Log -Encoding UTF8 -Value ("{0}  {1}" -f (Get-Date -Format 'yyyy-MM-dd HH:mm:ss'), $msg)
}

function Show([string]$text, [string]$icon) {
    [System.Windows.Forms.MessageBox]::Show($text, 'kadai-bot', 'OK', $icon) | Out-Null
}

# 形を確かめる（トークンそのものはログに残さない）
if ($Url -notmatch '^moodlemobile://token=[A-Za-z0-9+/=%_-]+$') {
    Write-Log '形が違う文字列を受け取ったので無視しました'
    Show "moodlemobile://token=… の形ではないため、何もしませんでした。" 'Warning'
    exit 1
}

try {
    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = 'ssh.exe'
    $psi.Arguments = "-o BatchMode=yes -o ConnectTimeout=15 $SshHost `"$Remote`""
    $psi.UseShellExecute = $false
    $psi.CreateNoWindow = $true
    $psi.RedirectStandardInput = $true
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $psi.StandardOutputEncoding = [System.Text.Encoding]::UTF8
    $psi.StandardErrorEncoding = [System.Text.Encoding]::UTF8

    $p = [System.Diagnostics.Process]::Start($psi)
    $p.StandardInput.Write($Url)   # トークンはコマンドの引数ではなく、標準入力で渡す
    $p.StandardInput.Close()
    $outTask = $p.StandardOutput.ReadToEndAsync()
    $errTask = $p.StandardError.ReadToEndAsync()
    if (-not $p.WaitForExit(180000)) {
        $p.Kill()
        throw 'サーバーから 3 分以内に応答がありませんでした。'
    }
    $out = ($outTask.Result + $errTask.Result).Trim()

    if ($p.ExitCode -eq 0) {
        Write-Log 'トークンを保存しました'
        Show ("HOPE のトークンをサーバーに保存しました。`n`n" + $out) 'Information'
    } else {
        Write-Log ("失敗しました（終了コード {0}）: {1}" -f $p.ExitCode, $out)
        Show ("トークンを保存できませんでした。`n`n" + $out) 'Error'
        exit 1
    }
} catch {
    Write-Log ("失敗しました: " + $_.Exception.Message)
    Show ("サーバーに接続できませんでした。`n`n" + $_.Exception.Message + "`n`nPowerShell で ssh $SshHost が使えるか確かめてください。") 'Error'
    exit 1
}
