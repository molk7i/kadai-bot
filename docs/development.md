# 開発の進め方（カンバン）

GitHub Projects のボードで進捗を管理する。

## ボードの列

| 列 | 意味 | カードが移る方法 |
|---|---|---|
| Backlog | いつかやる | Issue を作ると自動で入る |
| Todo | 次にやる（今のマイルストーンの分） | 手で移す |
| In Progress | 作業中 | 手で移す（同時に 2 枚まで） |
| In Review | PR を出して確認待ち | 手で移す |
| Done | 完了 | PR がマージされて Issue が閉じると自動で移る |

## 1 枚の Issue の流れ

1. マイルストーン順に、Backlog から Todo へ数枚移す
2. 着手するカードを In Progress へ移す
3. ブランチを作る（名前は `feat/3-hope-client` のように「種類/Issue 番号-内容」）
4. 実装してテストが通ったら PR を出す。本文に `Closes #3` と書く → カードを In Review へ
5. PR の差分を確認してマージ → Issue が自動で閉じ、カードが Done へ

## 決まりごと

- Issue のタイトルや PR には、対応する要件 ID（例：`FR-01`）を書く
- コミットメッセージは `feat: HOPE から課題を取得 (FR-01)` の形（`feat` / `fix` / `docs` / `chore` / `test`）
- `main` は常に動く状態にする。直接 push せず PR を通す
- 作業中に見つけた別の作業は、その場で直さず新しい Issue にする
- 仕様を変えるときは、先に `docs/` を直す PR を出す

## ラベル

| ラベル | 意味 |
|---|---|
| `type:feature` / `type:chore` / `type:docs` / `type:bug` | 作業の種類 |
| `area:hope` / `area:token` / `area:notify` / `area:line` / `area:discord` / `area:infra` | 関係する部分 |
| `priority:must` / `priority:should` | v1.0 に必須か、入れたいか |

## マイルストーン

M1〜M6（[仕様書](03-specification.md) 14.1）。マイルストーンの画面で達成率が見られる。
