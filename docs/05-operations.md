# 05. 運用手順書

自宅サーバー（`molk7ihomeserver`）で kadai-bot を動かし続けるための手順です。

---

## 1. 置き場所

| もの | 場所 |
|---|---|
| ソース・`compose.yaml`・`.env`（600） | `~/apps/kadai-bot/` |
| 状態ファイル `state.json` | `/mnt/data/apps/kadai-bot/` |
| HOPE のトークン（600） | `/mnt/data/apps/kadai-bot/secrets/` |

どちらも restic の毎日のバックアップ（`~/apps`・`/mnt/data`）に入っています。

## 2. よく使うコマンド

`~/apps/kadai-bot` で実行します。

| したいこと | コマンド |
|---|---|
| 最新版に更新して起動し直す | `git pull && docker compose build && docker compose up -d` |
| 動いているか見る | `docker compose ps` |
| ログを見る | `docker compose logs --tail 50` ／ ずっと見る: `docker compose logs -f` |
| 警告・エラーだけ見る（直近 24 時間） | `docker compose logs --since 24h \| grep -E 'level=(WARN\|ERROR)'` |
| 止める ／ 起動する | `docker compose stop` ／ `docker compose up -d` |
| 今後 48 時間の課題 | `docker compose run --rm kadai-bot preview` |
| 送る予定を確認（送らない） | `docker compose run --rm kadai-bot -dry-run once` |
| テスト通知 | `docker compose run --rm kadai-bot test`（`test line` / `test discord`） |
| LINE の残り通数 | `docker compose run --rm kadai-bot quota` |
| HOPE のトークンの状態 | `docker compose run --rm kadai-bot token-status` |
| HOPE のトークンを取り直す | 通知の URL を開いてログイン（[ハンドラー](../tools/token-handler/README.md)）／ `docker compose run --rm kadai-bot token` |

## 3. ふだんの確認（週 1 回・1 分）

1. `docker compose ps` で `Up` になっている
2. 警告・エラーのログ（上の表）に、見慣れないものが無い
3. 朝・夜の一覧が LINE と Discord の両方に届いている
4. `quota` で LINE の残りに余裕がある

## 4. 試験運用（2 週間）→ v1.0

[要求定義書](01-requirements.md) 7 章の成功基準を、2 週間かけて確かめます。結果は Issue #24 にコメントで残します。

### 始める前
- [ ] `git pull && docker compose build && docker compose up -d` で最新版にした
- [ ] `test` で LINE と Discord の両方にテスト通知が届いた
- [ ] `token-status` が「有効」
- [ ] Discord で `ヘルプ` に返事がある
- [ ] 開始日をメモした：____年__月__日

### 毎日（届いたものを見るだけ）
- [ ] 朝 7:00 と夜 20:00 の一覧が届いた
- [ ] 締切の 1 時間前通知が届いた（その日に締切があれば）
- [ ] 同じ通知が二重に届いていない
- [ ] 提出済みの課題の通知が来ていない

おかしなことがあったら、その場で Issue を立てる（「不具合」テンプレート）。

### 終わったとき（成功基準）
| # | 基準 | 確かめ方 |
|---|---|---|
| 1 | 未提出の課題の 1 時間前通知が、漏れなく LINE に届いた（2 分以内） | 期間中の締切を HOPE で振り返り、LINE の履歴と見比べる |
| 2 | 提出済みの課題の通知が 1 件も無い | LINE・Discord の履歴を見る |
| 3 | 二重に届いた通知が無い（再起動をはさんでも） | 期間中に 1 回 `docker compose restart` して確かめる |
| 4 | LINE の月の送信数が 200 通を超えない | `quota`（節約モードになったら Discord に知らせが来る） |
| 5 | ポートを外部に公開していない | `docker compose ps` の PORTS が空、`sudo ss -tlnp` に kadai-bot が無い |

すべて満たしたら：
- [ ] Issue #24 に結果を書いて閉じる
- [ ] `v1.0.0` のタグを打つ（GitHub の Releases →「Draft a new release」→ タグ `v1.0.0`）

## 5. 困ったとき

| 症状 | 原因と対処 |
|---|---|
| 「🔑 HOPE のトークンが切れました」が届いた | 通知の URL を PC で開いてログイン（ハンドラーなし: `docker compose run --rm kadai-bot token`）。保存済みの課題の締切通知は続いています |
| 何も届かない | `docker compose ps` で止まっていないか → `docker compose logs --tail 50` で ERROR を探す → `test` で送り先を確かめる |
| LINE にだけ届かない | `quota` で停止モードになっていないか（月が替わると戻ります）。`test line` の結果を見る |
| Discord の Bot が返事をしない | ログに「Discord Bot を止めました」があれば、その理由（トークン・Message Content Intent）を直して `docker compose up -d` |
| 推定締切が間違っている | Discord で `推定一覧` → `推定削除 番号` |
| 起動しない（「state.json を読めません」） | 状態ファイルが壊れています。`/mnt/data/apps/kadai-bot/state.json` を別名に退避して起動すると空から始まります（送信済みの記録が消えるので、近い通知が一度だけ重複することがあります）。restic から戻すこともできます |
| サーバーごと止まっていた | 起動すれば自動で動き出します。止まっていた間に過ぎた締切の通知は送りません。朝・夜の一覧は予定時刻から 3 時間以内なら送ります |

## 6. バックアップから戻す

```bash
docker compose stop
sudo restic -r /srv/backup/restic snapshots --path /mnt/data          # 戻したい日時を探す
sudo restic -r /srv/backup/restic restore <スナップショットID> \
  --target / --include /mnt/data/apps/kadai-bot
docker compose up -d
```

`.env` は `~/apps/kadai-bot` ごと、同じ方法で戻せます。
