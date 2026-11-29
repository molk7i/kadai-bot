#!/bin/bash
# kadai-bot: moodlemobile:// を受け取るアプリを消す（Mac 用）
set -euo pipefail
APP="$HOME/Applications/KadaiBotToken.app"
LSREGISTER=/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister
if [ -d "$APP" ]; then
  "$LSREGISTER" -u "$APP" || true
  rm -rf "$APP"
  echo "消しました: $APP"
else
  echo "アプリはありません。"
fi
