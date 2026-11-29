# 03. 仕様書（基本設計・詳細設計）

[02 要件定義書](02-requirements-definition.md) の要件をどう実現するかを定める。

---

## 1. 技術選定

| 項目 | 採用 | 理由 |
|---|---|---|
| 言語 | Go 1.26 | 参考実装と同じ。単一バイナリで軽く、distroless で動く |
| Discord | 標準ライブラリだけで実装（Webhook・REST・Gateway の WebSocket） | 使う機能が少なく、外部ライブラリに頼らないほうが安全で軽い |
| LINE | 標準ライブラリの `net/http` で直接呼ぶ | 使う API が数本だけで、SDK は不要 |
| 永続化 | JSON ファイル | 1 人用でデータが小さい。DB は不要 |
| 実行環境 | Docker Compose（distroless/static, nonroot） | サーバーのルールに合わせる |
| CI | GitHub Actions | `go vet` / `go test` |

## 2. ディレクトリ構成

### 2.1 リポジトリ

```
kadai-bot/
├── cmd/kadai-bot/main.go        # 起動・サブコマンド
├── internal/
│   ├── config/                  # .env 読み込み・検証
│   ├── hope/                    # HOPE (Moodle) クライアント
│   ├── deadline/                # 未対応判定・締切通知・一覧の生成
│   ├── items/                   # 新しい課題の検知
│   ├── infer/                   # 説明文からの締切推定
│   ├── notify/                  # 共通の通知モデル・ルーター
│   │   ├── discord/             # Discord Webhook 送信
│   │   └── line/                # LINE Push 送信・通数管理
│   ├── command/                 # コマンド解釈（Discord から独立）
│   ├── remind/                  # リマインド予約・時刻解析
│   ├── bot/discord/             # Discord Bot（command を呼ぶだけ）
│   └── store/                   # 状態ファイルの読み書き
├── docs/                        # この仕様書群
├── tools/token-handler/         # moodlemobile:// ハンドラー（Windows / Mac）
├── .github/workflows/ci.yml
├── compose.yaml
├── Dockerfile
├── .env.example
└── README.md
```

### 2.2 サーバー上

| パス | 内容 |
|---|---|
| `~/apps/kadai-bot/` | リポジトリの clone、`.env`（600） |
| `/mnt/data/apps/kadai-bot/` | `state.json`（課題のキャッシュ・送信済み・推定締切・リマインド）、`secrets/`（HOPE のトークン） |

## 3. 処理の流れ

### 3.1 全体

HOPE からの **取得** と、通知の **判定** を別のループに分ける（FR-07）。

```mermaid
sequenceDiagram
  participant F as 取得ループ（20分）
  participant C as 保存データ（キャッシュ）
  participant J as 判定ループ（1分）
  participant H as HOPE
  participant R as ルーター
  participant D as Discord
  participant L as LINE
  F->>H: タイムライン（1時間ごとに新しい課題も）
  H-->>F: 課題の締切一覧
  F->>C: 保存
  J->>C: 読むだけ（HOPE にはアクセスしない）
  J->>J: 閾値を切った課題・一覧の時刻を判定
  J->>H: 送る直前に提出状況を確認（FR-08）
  H-->>J: 未提出
  J->>R: 通知リスト（共通形式）
  R->>D: 1件ずつ Embed で送信
  R->>L: まとめて 1 回の Push（最大5吹き出し）
  R->>J: 送り先ごとに送信済みを記録
```

### 3.2 各ループの手順

**取得ループ（`HOPE_FETCH_INTERVAL`、既定 20 分）**

1. トークンファイルを読み直す（FR-56）
2. タイムラインから、今後 8 日分のイベントを取得し、`modulename = assign` だけを残す（FR-01, 02）
   - トークン無効なら `token_expired` を生成（FR-06）し、キャッシュは前回のまま使う
3. 前回の取得から 1 時間以上たっていれば、新しい課題を調べる（FR-04）。見つかれば `new_item` を生成
4. キャッシュ（`state.json` の `hope_cache`）を保存

**判定ループ（1 分ごと）**

1. キャッシュの各課題について、残り時間が閾値（`REMIND_BEFORE`）を切っていて未送信なら候補にする（FR-10, 11）
2. 候補があれば、その課題の提出状況を HOPE で確認し、提出済みなら候補から外してキャッシュからも消す（FR-08）
3. 朝・夜の一覧の時刻になったら、**その場で取得ループを 1 回実行してから** 一覧を作る（FR-12〜14）
4. LINE の通数を確認し、モードを更新（FR-33, 34）
5. 取得ループが生成した通知と合わせて、ルーターに渡して送信（4 章）
6. 古い記録を掃除して保存

**HOPE へのアクセス数の見込み（1 日）**

| 処理 | 回数 |
|---|---|
| 取得ループ（20 分ごとにタイムライン 1 回） | 72 |
| 新しい課題の確認（1 時間ごとに履修コース 1 回＋課題一覧 1 回） | 48 |
| 新しい課題の提出状況の確認 | 数回 |
| 送る直前の確認（締切前通知の数だけ） | 数回 |
| 一覧の直前の取得（朝・夜） | 2 |
| お知らせ（3 時間ごとにフォーラム一覧 1 回＋科目ごとに 1 回、10 科目の場合） | 約 90 |
| **合計** | **約 220 回**（5 分おき・全活動対象の参考実装は 1 日 1,000 回以上） |

### 3.3 HOPE トークンの扱い

**保存場所**

| ファイル | 中身 | 書くもの |
|---|---|---|
| `/data/secrets/hope_token` | トークン（600） | `token` コマンド |
| `/data/secrets/hope_token.json` | 取得日時、確認できた名前、ログイン URL の passport（600） | `token` / `token-url` コマンド |
| `/data/state.json` の `hope_token` | 最後に有効と確認した日時、失効を検知した日時、寿命 | 常駐側 |

- `token` コマンドは常駐中のアプリと別の処理として動くため、`state.json` には書かない（同時に書いて記録が消えるのを防ぐ）
- `.env` の `MOODLE_TOKEN` は、トークンファイルが無いときの初期値としてだけ使う
- 保存する前に HOPE で名前を取得して確認し、使えないトークンでは上書きしない
- passport は 24 時間たったら署名の確認に使わない。署名が合わなくても、HOPE で確認できれば警告を出して保存する

**取り直しの流れ（FR-57）**

```mermaid
sequenceDiagram
  participant U as あなた
  participant B as ブラウザ（Windows / Mac）
  participant S as HOPE（大学 SSO）
  participant P as moodlemobile:// ハンドラー
  participant K as サーバー（kadai-bot）
  K->>U: LINE / Discord「トークンが切れました」＋ログイン URL
  U->>B: URL を開いて、いつも通りログイン
  B->>S: SSO ログイン
  S-->>B: moodlemobile://token=… へ移動
  B->>P: OS がハンドラーを起動
  P->>K: ssh homeserver で token --stdin に渡す
  K->>S: 新しいトークンで動作確認（名前を取得）
  K->>U: 「◯◯さんとして再設定しました」
```

- ログイン URL は `kadai-bot token-url` が作る（`/admin/tool/mobile/launch.php?service=moodle_mobile_app&passport=…&urlscheme=moodlemobile`）。`passport` は `hope_token.json` に保存し、戻ってきたトークンの署名確認に使う
- ハンドラーは `tools/token-handler/` に置く
  - Windows：`HKCU\Software\Classes\moodlemobile` に登録する PowerShell スクリプト
  - Mac：URL スキームを登録した小さなアプリ（AppleScript）
  - どちらも、受け取った文字列を標準入力で `ssh homeserver 'cd ~/apps/kadai-bot && docker compose run --rm -T kadai-bot token --stdin --strict'` に渡すだけ。**サーバー側に新しい待ち受けポートは作らない**
  - `--strict`：どの Web サイトからでもハンドラーを呼べるため、kadai-bot が作ったログイン URL の passport と署名が一致するものだけを保存する
  - 導入手順は `tools/token-handler/README.md`
  - Moodle 公式アプリが同じ PC に入っているとスキームが競合する。その場合は従来どおり手で貼り付ける
- 手で貼り付ける方法（開発者ツールから `moodlemobile://token=…` をコピー → `token`）も残す

**寿命の管理（FR-58）**

- `state.json` の `hope_token` に、取得日時・最後に有効を確認した日時・失効を検知した日時を記録
- 1 回目の失効で寿命（取得から失効まで）が分かったら、次からは「取得日時＋寿命−7 日」に `token_expiring` を送る
- 寿命がまだ分からないあいだは、取得から 30 日ごとに「取得から N 日たちました」を Discord にだけ送る

## 4. 通知の種類と送り先

### 4.1 種類一覧

| 種類 ID | 内容 | 緊急度 | 重複防止キー | 有効期限 | 既定の送り先 |
|---|---|---|---|---|---|
| `deadline_72h` | 締切 3 日前 | 中 | `deadline:{イベントID}:{締切unix}:72h` | 締切時刻 | Discord |
| `deadline_24h` | 締切 24 時間前 | 中 | `deadline:{イベントID}:{締切unix}:24h` | 締切時刻 | Discord |
| `deadline_1h` | 締切 1 時間前 | 高 | `deadline:{イベントID}:{締切unix}:1h` | 締切時刻 | **LINE**, Discord |
| `digest_morning` | 朝の一覧 | 低 | `digest:morning:{YYYY-MM-DD}` | 指定時刻＋3h | **LINE**, Discord |
| `digest_night` | 夜の一覧 | 低 | `digest:night:{YYYY-MM-DD}` | 指定時刻＋3h | **LINE**, Discord |
| `digest_weekly` | 週のまとめ（金曜の夜に土曜〜次の日曜） | 低 | `digest:weekly:{YYYY-MM-DD}` | 指定時刻＋3h | **LINE**, Discord |
| `forum_post` | HOPE のお知らせの新着（本文の冒頭付き） | 中 | `forum:{discussionID}` | 投稿から 7 日 | Discord |
| `forum_digest` | その日のお知らせの件名のまとめ（夜の一覧と一緒） | 低 | `forum_digest:{YYYY-MM-DD}` | 指定時刻＋3h | **LINE**（Discord には送らない） |
| `new_item` | 新しい課題 | 中 | `new:assign:{ID}` | 7 日 | **LINE**, Discord |
| `token_expiring` | HOPE トークンの失効予告（7 日前） | 中 | `token_expiring:{取得日}` | 失効予定日 | **LINE**, Discord |
| `token_expired` | HOPE トークン切れ（ログイン URL 付き） | 高 | `token:{検知日}` | なし | **LINE**, Discord |
| `line_quota` | LINE 通数の警告 | 中 | `quota:{saving\|stopped}:{YYYY-MM}` | 月末 | Discord のみ（固定） |
| `test` | テスト通知 | 低 | なし | なし | コマンドで指定 |

- 締切の閾値は `REMIND_BEFORE` で変えられる。種類 ID は `deadline_{閾値}`（例：`deadline_3h`）。
- 24 時間前通知を LINE の既定から外す理由：夜の一覧の「明日の締切」と内容が重なり、通数を節約できるため。

### 4.2 送り先の設定

```env
# 種類 ID をカンマ区切り。all = 全部、none = 送らない
DISCORD_EVENTS=all
LINE_EVENTS=deadline_1h,digest_morning,digest_night,digest_weekly,forum_digest,new_item,token_expiring,token_expired
```

### 4.3 共通の通知モデル

```go
type Level int // Low, Medium, High

type Notification struct {
    Kind      string    // 種類 ID（例: "deadline_1h"）
    Key       string    // 重複防止キー
    Title     string    // 例: "⏰ 締切1時間前: レポート課題3"
    Lines     []string  // 本文の行
    URL       string    // HOPE のリンク（無ければ空）
    Level     Level
    ExpiresAt time.Time // これを過ぎたら再送しない（ゼロ値は無期限）
}

type Sender interface {
    Name() string // "discord" / "line"
    Send(ctx context.Context, ns []Notification) (sent []string, err error) // 送れたキーを返す
}
```

### 4.4 ルーターの規則

1. 送り先ごとに、`*_EVENTS` に含まれ、かつ `sent[送り先][Key]` に無く、かつ `ExpiresAt` を過ぎていない通知を集める
2. 送り先ごとに `Send` を呼ぶ。**送り先どうしは独立**（片方の失敗で他方を止めない）
3. 戻り値の `sent` のキーだけを `sent[送り先]` に記録
4. 締切前通知で短い閾値を記録したら、同じイベントの長い閾値も記録（FR-11）
5. 締切から 2 日たった記録は削除

## 5. LINE 送信の詳細

### 5.1 使う API

| 用途 | API | 通数 |
|---|---|---|
| 送信 | `POST https://api.line.me/v2/bot/message/push` | 1 回＝1 通（宛先 1 人） |
| 上限の確認 | `GET https://api.line.me/v2/bot/message/quota` | 数えない |
| 当月の使用数 | `GET https://api.line.me/v2/bot/message/quota/consumption` | 数えない |

### 5.2 まとめ方

- 1 回の Tick で LINE 行きの通知を **1 回の Push** にまとめる
- 1 通知＝1 吹き出し（テキストメッセージ）。5 件を超える場合は、緊急度の高い順に 4 件をそのまま入れ、残りを 5 件目の吹き出しに「ほか N 件」として連結する
- 1 吹き出しは 5,000 文字以内（超えたら切り詰めて末尾に「…」）

吹き出しの例：

```
⏰ 締切1時間前
レポート課題3
情報システム論
11/28(土) 23:59（あと58分）
https://hope.fun.ac.jp/mod/assign/view.php?id=12345
```

### 5.3 再送と二重送信の防止

1. 送信前に、まとめた内容とリトライキー（UUID v4）を `state.json` の `line_pending` に保存
2. Push を呼ぶ（`X-Line-Retry-Key` を付ける）

| 応答 | 扱い |
|---|---|
| 200 | 成功。キーを送信済みにし、通数を +1、`line_pending` を消す |
| 409 | 同じキーが受理済み＝成功として扱う |
| 500 番台・タイムアウト | `line_pending` を残し、次の Tick で **同じキー・同じ内容** で再送 |
| 429 | quota API で確認。通数の上限なら「停止」モードへ。レート制限なら次の Tick で再送 |
| 400 / 401 / 403 | 内容か設定の誤り。再送せず、Discord に警告し、ログに記録 |

- リトライキーの有効期間は 24 時間なので、`line_pending` が 23 時間を超えたら破棄する（期限切れの通知は送らない）
- 再送時、`line_pending` の中身のうち `ExpiresAt` を過ぎたものは除いてから送る。全部過ぎていれば破棄

### 5.4 通数の管理

| モード | 条件（残り＝上限−使用数） | 送るもの |
|---|---|---|
| 通常 | 残り > 30 | `LINE_EVENTS` のすべて |
| 節約 | 1 ≦ 残り ≦ 30 | `deadline_1h` と `token_expired` だけ |
| 停止 | 残り ≦ 0、または上限による 429 | LINE には送らない |

- 使用数は、アプリの記録と `consumption` API の値の **大きいほう** を使う
- `quota` / `consumption` は起動時と 1 時間ごとに確認する
- モードが変わったら、`line_quota` を Discord に 1 回送る
- 月が替わったら（JST）記録をリセットして通常モードに戻す
- 閾値は `LINE_SAVING_THRESHOLD`（既定 30）で変えられる

**既定設定での月の見込み**

| 通知 | 見込み |
|---|---|
| 朝・夜の一覧 | 約 60 通 |
| 1 時間前通知（週 10 件、同時刻のものは 1 通にまとまる） | 約 40 通以下 |
| 新しい課題（1 時間ごとの確認でまとめて 1 通） | 約 20 通 |
| **合計** | **約 120 通**（上限 200 に対して約 80 通の余裕） |

## 6. Discord 送信の詳細

### 6.1 Webhook（通知）

- 1 通知＝1 メッセージ（Embed 1 件）。タイトル 256 文字、本文 4,096 文字以内に切り詰める
- 色：高＝赤、中＝オレンジ、低＝青、警告＝灰
- 429 のときは `Retry-After` に従い、その Tick 内で 1 回だけ待って再送。だめなら次の Tick

### 6.2 Bot（リマインド・コマンド）

`REMIND_CHANNEL_ID` のチャンネルでだけ反応する。コマンドは `internal/command` が解釈し、Bot は受け渡しだけをする。

| 入力 | 動作 |
|---|---|
| `レポート提出` → `明日の9時` | 時刻を聞き返して予約 |
| `明日9時にレポート`／`30分後に洗濯物` | その場で予約 |
| `キャンセル`／`やめて` | 入力中の予約をやめる |
| `一覧` | 予約の一覧 |
| `変更 1 明日の10時` | 1 番の時刻を変える |
| `削除 1` | 1 番を取り消す |
| 通知への返信で `10分後`／`スヌーズ` | 同じ内容で予約し直す |
| `課題` | 今週（日曜 24:00 まで）の未提出一覧（番号付き） |
| `詳細 番号` | 「課題」の番号の課題の説明文（長ければ分けて送る） |
| `推定一覧`／`推定削除 3` | 推定締切の確認・取り消し |
| `ヘルプ` | 使い方 |

時刻の書き方：`明日の9時`、`10/12 9:00`、`10月12日の13時`、`月曜の18時`、`来週の水曜 10時`、`午後3時`、`21時半`、`30分後`、`1時間半後`、`3日後`

```go
// command パッケージの入口（Discord にも将来の LINE にも依存しない）
type Request struct {
    Source  string // "discord"（将来 "line"）
    UserID  string
    Text    string
    ReplyTo string // 返信先メッセージ ID（スヌーズ用）
}
type Response struct {
    Text string
}
func (h *Handler) Handle(ctx context.Context, req Request) (Response, bool)
```

## 7. 締切推定（FR-05）

参考実装の規則を引き継ぐ。

- 読み取る表現：`11月20日`、`11/20 23:59`、`11月20日(金)17時まで`、`来週月曜`、`正午`、`(Fri)` など
- 相対表現（来週月曜など）は課題の更新日時（`timemodified`）を基準にする
- **自動登録の条件**（すべて満たす日付がちょうど 1 つ）：月と日がある／時刻がある／近くに「締切」「期限」「まで」「提出」などがある／括弧の曜日があれば一致する
- 条件を満たさないものは「候補」として通知に表示するだけ
- HOPE 側で締切が設定されたら、推定は破棄して HOPE を優先
- 説明文の締切が HOPE の締切より **早い** 場合は警告を付け、早いほうも通知対象にする
- 年が書いていない日付は、課題の更新日時の 14 日前以降でいちばん近い年とする
- 新しく読み取ったら Discord にだけ知らせる（`inferred`、取り消しは Discord の Bot で行うため）。初めての検知のときは記録だけ
- 推定締切は「（説明文から推定）」を付けて、締切前通知・朝夜の一覧の対象にする。提出済みなら止める
- 締切から 2 日たった推定は消す

## 8. データ仕様

### 8.1 state.json

```json
{
  "version": 1,
  "sent": {
    "discord": { "deadline:123:1764341940:1h": "2026-11-28T22:59:30+09:00" },
    "line":    { "digest:morning:2026-11-28":  "2026-11-28T07:00:12+09:00" }
  },
  "line_pending": {
    "retry_key": "6f1c…",
    "created_at": "2026-11-28T22:59:30+09:00",
    "items": [ { "kind": "deadline_1h", "key": "…", "title": "…", "lines": ["…"], "url": "…", "expires_at": "…" } ]
  },
  "line_usage": { "month": "2026-11", "count": 87, "limit": 200, "mode": "normal" },
  "hope_cache": {
    "fetched_at": "2026-11-28T22:40:00+09:00",
    "assignments": [ { "id": 123, "cmid": 12345, "instance": 678, "module": "assign", "name": "レポート課題3",
                       "course_id": 7, "course": "情報システム論", "due": "2026-11-28T23:59:00+09:00", "url": "…" } ]
  },
  "hope_token": {
    "last_valid_at": "2026-11-28T22:40:00+09:00"
  },
  "token_alerted": false,
  "known_courses": { "1234": true },
  "known_items": { "assign:5678": true },
  "last_scan": "2026-11-28T22:00:00+09:00"
}
```

- 書き込みは一時ファイル（`state.json.tmp-…`）に書いてから置き換え、パーミッションは 600（NFR-REL-02）
- 値が無い項目（`hope_token.expired_at`、`lifetime_days` など）は省略される
- `version` はファイル形式の版。知らない版なら起動を止める（将来形式を変えるときは、ここで移行処理を書く）
- `sent` の記録は、送信から 14 日たったら削除する

### 8.2 リマインド（state.json の `reminders`・`fired`）

```json
{
  "reminder_seq": 3,
  "reminders": [
    { "id": 2, "source": "discord", "user_id": "…", "channel_id": "…",
      "content": "レポート提出", "at": "2026-11-30T09:00:00+09:00", "created_at": "…" }
  ],
  "fired": { "通知したメッセージ ID": { "id": 1, "content": "洗濯物", "…": "…", "fired_at": "…" } }
}
```

- Bot と判定ループが同じプロセスで書き換えるため、別ファイルにせず `state.json` に置く
- 予約は 1 人 50 件まで、内容は 200 文字まで
- `fired` は返信によるスヌーズのため 3 日間残す
- 送れなかった予約は毎分再送し、1 日たったら諦める

### 8.2.1 説明文（state.json の `descriptions`）

新しい課題の検知（1 時間ごと）のついでに、履修中の科目の課題の説明文を HTML を外して保存する（1 件 6,000 文字まで）。「詳細 番号」で返す。新しい課題の通知には冒頭を付ける（Discord 約 300 字、LINE 約 100 字）。

### 8.3 推定締切（state.json の `inferred`）

推定締切の一覧（番号、課題、科目、推定締切、HOPE の締切、説明文の抜き出し、取り消し済みフラグ）。キーは `assign:{assignid}`。
同じプロセスの Discord Bot（「推定削除」）からも書き換えるため、別ファイルにせず `state.json` に置く。

## 9. 設定（.env）

| 変数 | 既定値 | 必須 | 説明 |
|---|---|---|---|
| `MOODLE_URL` | `https://hope.fun.ac.jp` | | HOPE の URL |
| `MOODLE_TOKEN` | | | HOPE のトークンの初期値（トークンファイルが無いときだけ使う） |
| `HOPE_TOKEN_FILE` | `/data/secrets/hope_token` | | HOPE のトークンの保存先（`token` コマンドが書き込む） |
| `HOPE_FETCH_INTERVAL` | `20m` | | HOPE からの取得間隔（5m 以上） |
| `FORUM_INTERVAL` | `3h` | | HOPE のお知らせを調べる間隔（1h 以上、`off` で無効） |
| `TARGET_MODULES` | `assign` | | 対象にする活動（将来 `assign,quiz` など） |
| `REMIND_BEFORE` | `72h,24h,1h` | | 締切の何時間前に通知するか（72h は「3日前」と表示） |
| `DIGEST_TIME` | `07:00` | | 朝の一覧（`off` で無効） |
| `NIGHT_DIGEST_TIME` | `20:00` | | 夜の一覧（`off` で無効） |
| `WEEKLY_DIGEST` | `fri 20:00` | | 週のまとめ（土曜〜次の日曜の締切）。`金 20:00` の形でも可。`off` で無効 |
| `TZ_NAME` | `Asia/Tokyo` | | タイムゾーン |
| `DATA_DIR` | `/data` | | 状態ファイルの置き場所（コンテナ内） |
| `DISCORD_WEBHOOK_URL` | | ※ | 通知用 Webhook |
| `DISCORD_EVENTS` | `all` | | Discord に送る種類 |
| `DISCORD_BOT_TOKEN` | | | 空なら Bot を使わない |
| `REMIND_CHANNEL_ID` | | ※ | Bot が反応するチャンネル（Bot 使用時は必須） |
| `REMIND_MENTION_USERS` | | | 通知時にメンションする人 |
| `LINE_CHANNEL_ACCESS_TOKEN` | | ※ | 空なら LINE を使わない |
| `LINE_TO` | | ※ | 宛先の userId（`U` で始まる） |
| `LINE_EVENTS` | `deadline_1h,digest_morning,digest_night,digest_weekly,forum_digest,new_item,token_expiring,token_expired` | | LINE に送る種類 |
| `LINE_SAVING_THRESHOLD` | `30` | | 残りがこれ以下で節約モード |

※ 送り先は Discord と LINE のどちらか一方以上が必須。LINE を使う場合はトークンと `LINE_TO` の両方が必須。

## 10. コマンド

| コマンド | 動作 |
|---|---|
| `kadai-bot` | 常駐（確認ループ＋Discord Bot） |
| `kadai-bot once` | 1 回だけ確認・通知 |
| `kadai-bot preview` | 今後 48 時間の未対応イベントを表示 |
| `kadai-bot test [line\|discord\|all]` | テスト通知（既定 all） |
| `kadai-bot quota` | LINE の上限・使用数・モードを表示 |
| `kadai-bot token` | ログイン URL を表示し、貼り付けたトークンを確認してトークンファイルに保存 |
| `kadai-bot token --stdin [--strict]` | 標準入力の `moodlemobile://token=…` を受け取って保存（ハンドラー用。`--strict` は署名が一致するものだけ） |
| `kadai-bot token-url` | ログイン URL だけを表示（`passport` を保存） |
| `kadai-bot token-status` | 取得日時・最後の確認日時・推定寿命を表示 |
| `-dry-run` | 送らずに「送り先: 内容」を表示 |

コンテナ内で実行する例：`docker compose run --rm kadai-bot preview`

## 11. エラー処理

| 事象 | 動作 |
|---|---|
| HOPE トークン無効 | `token_expired`（ログイン URL 付き）を 1 回送る。以降は取得ループごとにトークンファイルを読み直し、有効になったら状態を戻して「再設定しました」を送る |
| 送る直前の確認に失敗 | 確認できなかったことは無視して通知を送る（見逃しより、提出後の通知のほうが害が小さい） |
| HOPE に接続できない | ログに出し、次の Tick で再試行。通知は送らない |
| 新しい課題の確認に失敗 | ログのみ。締切通知は続ける |
| Discord 送信失敗 | 未送信のまま次の Tick で再送（有効期限内のみ） |
| LINE 送信失敗 | 5.3 のとおり |
| 状態ファイルが壊れている | 起動を止めてエラーを表示（勝手に初期化しない） |
| 設定値が不正 | 起動時にエラーで止まる |

## 12. デプロイ

### 12.1 compose.yaml

```yaml
services:
  kadai-bot:
    build: .
    env_file: .env
    environment:
      DATA_DIR: /data
      TZ: Asia/Tokyo
    volumes:
      - /mnt/data/apps/kadai-bot:/data
    restart: unless-stopped
    # ports は書かない（待ち受けしない）
```

### 12.2 初回の準備

```bash
sudo mkdir -p /mnt/data/apps/kadai-bot/secrets
sudo chown -R 65532:65532 /mnt/data/apps/kadai-bot   # distroless の nonroot
sudo chmod 700 /mnt/data/apps/kadai-bot/secrets
cd ~/apps && git clone git@github.com:molk7i/kadai-bot.git && cd kadai-bot
cp .env.example .env && chmod 600 .env               # 値を記入
docker compose run --rm kadai-bot token              # HOPE にログインしてトークンを保存
docker compose run --rm kadai-bot test all
docker compose up -d --build
```

### 12.3 更新

```bash
cd ~/apps/kadai-bot && git pull && docker compose up -d --build
```

## 13. テスト方針

| 対象 | 方法 |
|---|---|
| 時刻解析・締切推定 | 表形式の単体テスト（参考実装のテストケースを参考に） |
| 通知の判定 | 時計を差し替えて、閾値の前後・再起動・0:00 締切などを確認。判定ループが HOPE を呼ばないこと、送る直前の確認で提出済みが外れることを確認 |
| トークン | `--stdin` の受け取り、ファイルの読み直し、寿命の推定と予告 |
| ルーター | 偽の Sender で「片方失敗」「期限切れ」「重複」を確認 |
| LINE 送信 | `httptest` で 200 / 409 / 429 / 500 / 400 を返し、再送とモード遷移を確認 |
| 状態ファイル | 保存と読み込み、アトミック書き込み、壊れたファイル・知らない版の扱い |
| 結合 | `-dry-run once` を本番トークンで実行し、目視確認 |

## 14. 開発の進め方（GitHub）

- ブランチ：`main` は常に動く状態。作業は `feat/…`、`fix/…`、`docs/…` で行い、PR でマージ
- Issue：要件 ID（例：`FR-31`）をタイトルに入れて、仕様との対応を追えるようにする
- コミットメッセージ：`feat: LINE への Push 送信 (FR-30)` のように種類と要件 ID を書く
- CI：PR ごとに `go vet ./...` と `go test ./...`
- `.env`、`*.json`（状態ファイル）は `.gitignore` に入れる
- リリース：マイルストーンの完了時にタグ（`v0.1.0` など）を打つ

### 14.1 マイルストーン

| M | 内容 | 主な要件 |
|---|---|---|
| M1 | 土台：設定、HOPE クライアント、課題の取得とキャッシュ、トークンファイル、トークン切れ検知、`token`・`preview` | FR-01, FR-02, FR-06, FR-50, FR-52, FR-56 |
| M2 | 判定ループ、送る直前の確認、通知モデルとルーター、Discord Webhook、締切通知・一覧、`once`・`-dry-run` | FR-07, FR-08, FR-10〜16, FR-20〜22, FR-40, FR-53, FR-54 |
| M3 | LINE Push、まとめ送信、リトライ、通数管理 | FR-30〜34, FR-51, FR-55 |
| M4 | 新しい課題の検知、締切推定 | FR-04, FR-05, FR-15 |
| M5 | Discord Bot（コマンド部品の分離、リマインド、課題一覧） | FR-41〜45 |
| M6 | トークン受け取りのハンドラー、寿命の管理、サーバーへの配置、2 週間の試験運用 → v1.0 | FR-57, FR-58、01 の成功基準 |

## 15. 参考実装の扱い

- hope-notifier にはライセンスの記載が見当たらない。ライセンスのないコードは、原則として作者以外が複製・改変・公開してよいとは限らない（法的な判断ではないので、気になる場合は作者に確認する）
- **推奨**：設計と API の使い方を参考にして、コードは自分で書く。README に「参考：KurenNagata/hope-notifier」と明記する
- fork して流用したい場合は、作者に許可を取るか、private リポジトリで個人利用にとどめる
