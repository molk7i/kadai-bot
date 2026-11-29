# HOPE のトークン受け取りハンドラー（FR-57）

HOPE にログインしたあとブラウザが開こうとする `moodlemobile://token=…` を PC で受け取り、
`ssh homeserver` で自宅サーバーの `kadai-bot token --stdin --strict` に渡します。
設定しておくと、**トークンが切れたときは、通知の URL を開いてログインするだけ**で取り直せます。

```
通知の URL を開く → いつも通り HOPE にログイン → 「アプリを開きますか？」で開く → 「保存しました」
```

## 前提

- その PC から `ssh homeserver` で、**パスワードなし（鍵）**でサーバーに入れること
- Moodle の公式アプリを PC に入れていないこと（同じ `moodlemobile://` を使うため、上書きされます）

## Windows

1. GitHub のリポジトリ画面で「Code」→「Download ZIP」を押して、展開する
2. `tools\token-handler\windows` フォルダで、アドレスバーに `powershell` と入力して Enter
3. 次を実行する

   ```powershell
   powershell -ExecutionPolicy Bypass -File .\install.ps1
   ```

   「登録しました」と「ssh homeserver: OK」が出れば完了です。

- 取り消し: `powershell -ExecutionPolicy Bypass -File .\uninstall.ps1`
- 記録: `%LOCALAPPDATA%\kadai-bot\token-handler.log`（トークンは書きません）

## Mac

1. リポジトリを clone するか ZIP を展開して、ターミナルで `tools/token-handler/mac` に移動する
2. 次を実行する

   ```bash
   bash install.sh
   ```

   `~/Applications/KadaiBotToken.app` ができて、「ssh homeserver: OK」が出れば完了です。

- 取り消し: `bash uninstall.sh`

## 試し方

サーバーでログイン用の URL を出して、PC のブラウザで開きます。

```bash
docker compose run --rm kadai-bot token-url
```

ログインすると、ブラウザが「kadai-bot（または PowerShell / KadaiBotToken）を開きますか？」と聞くので、**開く**を押します
（「常に許可」にチェックを入れると次から聞かれません）。少しして「HOPE のトークンをサーバーに保存しました」と出れば成功です。

## 安全のための仕組み

- `moodlemobile://` はどの Web サイトからでも開けるため、`--strict` を付けて、**kadai-bot が作ったログイン URL から戻ってきたトークン（署名が一致するもの）だけ**を保存します
- 保存する前に HOPE で名前を取得して確かめます。使えないトークンで今のトークンを上書きしません
- トークンはコマンドの引数ではなく、標準入力でサーバーに渡します

## うまくいかないとき

| 症状 | 確認すること |
|---|---|
| 「サーバーに接続できませんでした」 | PowerShell / ターミナルで `ssh homeserver` がパスワードなしで通るか。Tailscale がつながっているか |
| 「このアプリが作ったログイン URL から戻ってきたトークンではない」 | 通知に付いている URL か、`token-url` で出した URL を開き直す（URL は 24 時間有効） |
| ブラウザが何も聞いてこない | `install.ps1` / `install.sh` をもう一度実行する。ブラウザを再起動する |
| 手でやりたい | サーバーで `docker compose run --rm kadai-bot token`（従来どおり） |
