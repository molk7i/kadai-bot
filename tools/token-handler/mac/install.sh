#!/bin/bash
# kadai-bot: moodlemobile:// を受け取るアプリを作って登録する（Mac 用）
# 実行: ターミナルで  bash install.sh
set -euo pipefail
cd "$(dirname "$0")"

APP="$HOME/Applications/KadaiBotToken.app"
mkdir -p "$HOME/Applications"
rm -rf "$APP"
osacompile -o "$APP" handler.applescript

PLIST="$APP/Contents/Info.plist"
PB=/usr/libexec/PlistBuddy
$PB -c "Set :CFBundleIdentifier io.github.molk7i.kadai-bot-token" "$PLIST" 2>/dev/null \
  || $PB -c "Add :CFBundleIdentifier string io.github.molk7i.kadai-bot-token" "$PLIST"
$PB -c "Delete :CFBundleURLTypes" "$PLIST" 2>/dev/null || true
$PB -c "Add :CFBundleURLTypes array" "$PLIST"
$PB -c "Add :CFBundleURLTypes:0 dict" "$PLIST"
$PB -c "Add :CFBundleURLTypes:0:CFBundleURLName string moodlemobile" "$PLIST"
$PB -c "Add :CFBundleURLTypes:0:CFBundleURLSchemes array" "$PLIST"
$PB -c "Add :CFBundleURLTypes:0:CFBundleURLSchemes:0 string moodlemobile" "$PLIST"
$PB -c "Add :LSUIElement bool true" "$PLIST" 2>/dev/null || true

LSREGISTER=/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister
"$LSREGISTER" -f "$APP"

echo "登録しました: $APP"
echo
echo "サーバーへ鍵でログインできるか確かめます:"
if /usr/bin/ssh -o BatchMode=yes -o ConnectTimeout=10 homeserver 'echo ok' >/dev/null 2>&1; then
  echo "ssh homeserver: OK"
else
  echo "注意: ssh homeserver にパスワードなしで入れませんでした。鍵の設定を確認してください。"
fi
