# kadai-bot

HOPE（公立はこだて未来大学の Moodle）の未提出の課題を、締切前に LINE と Discord へ知らせる自分専用の Bot です。自宅サーバーで Docker 常駐させます。

> 開発中です。現在は設計文書のみです。

## ドキュメント

- [要求定義書](docs/01-requirements.md)
- [要件定義書](docs/02-requirements-definition.md)
- [仕様書](docs/03-specification.md)
- [拡張機能の検討](docs/04-extensions.md)

## 参考

- [KurenNagata/hope-notifier](https://github.com/KurenNagata/hope-notifier)：HOPE と Discord をつなぐ Bot。設計と API の使い方を参考にしています

## 開発

```bash
go test ./...                 # テスト
go run ./cmd/kadai-bot -h     # 使い方
docker compose build          # イメージのビルド
```

進め方は [開発の進め方](docs/development.md) を参照。
