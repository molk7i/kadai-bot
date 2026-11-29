# kadai-bot

HOPE（公立はこだて未来大学の Moodle）の未提出の課題を、締切前に **LINE と Discord** へ知らせる自分専用の Bot です。自宅サーバーで Docker 常駐させます（インターネットには公開しません）。

## できること

| | Discord | LINE |
|---|---|---|
| 締切の 3 日前・24 時間前・1 時間前 | ✓ | 1 時間前 |
| 朝 7:00「今日の締切」・夜 20:00「今日の残りと明日」 | ✓ | ✓ |
| 金曜 20:00「週のまとめ」（土曜〜次の日曜） | ✓ | ✓（夜の一覧と 1 通にまとめる） |
| 新しい課題が出た（説明文の冒頭付き） | ✓ | ✓ |
| HOPE のお知らせ（休講・締切延長など） | 新着ごと | 夜にまとめて 1 日 1 回 |
| 説明文から読み取った締切（HOPE に締切が無い課題） | ✓ | ✓ |
| HOPE のトークン切れ・切れる 7 日前の予告 | ✓ | ✓ |
| リマインドの予約（「明日9時にレポート」）・「課題」で今週の一覧・「詳細 番号」で説明文 | ✓（Bot） | ― |

- 提出済みの課題には送りません（送る直前に HOPE で確認）
- LINE は無料枠（月 200 通）に収まるよう、まとめて送り、残りが少なければ重要な通知だけにします
- HOPE への問い合わせは 20 分おき、お知らせは 3 時間おき（1 日 約 220 回）

## ドキュメント

- [要求定義書](docs/01-requirements.md) ／ [要件定義書](docs/02-requirements-definition.md) ／ [仕様書](docs/03-specification.md) ／ [拡張機能の検討](docs/04-extensions.md)
- [運用手順書](docs/05-operations.md)：更新・確認・試験運用・困ったとき
- [トークン受け取りハンドラー](tools/token-handler/README.md)：ブラウザでログインするだけでトークンを取り直す
- [開発の進め方](docs/development.md)

## 開発

```bash
go test ./...                 # テスト
go run ./cmd/kadai-bot -h     # 使い方
docker compose build          # イメージのビルド
```

外部ライブラリは使っていません（標準ライブラリのみ）。

## 参考

- [KurenNagata/hope-notifier](https://github.com/KurenNagata/hope-notifier)：HOPE と Discord をつなぐ Bot。設計と API の使い方を参考にしています
