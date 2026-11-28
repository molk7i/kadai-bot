// Package cli はコマンドライン引数を解釈し、サブコマンドに振り分ける。
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
)

// Version はビルド時に -ldflags で埋め込む。
var Version = "dev"

// 終了コード
const (
	ExitOK         = 0
	ExitError      = 1
	ExitUsage      = 2
	ExitNotImplYet = 3
)

const usage = `使い方:
  kadai-bot [オプション] [コマンド]

コマンド:
  (なし) / run     常駐して確認・通知する
  once             1 回だけ確認・通知して終了する
  preview          通知せず、今後 48 時間の未提出の課題を表示する
  test [line|discord|all]
                   テスト通知を送る（既定 all）
  quota            LINE の上限・使用数・モードを表示する
  token            HOPE のトークンを取得して保存する（--stdin で標準入力から）
  token-url        HOPE のログイン URL を表示する
  token-status     HOPE のトークンの取得日時・推定寿命を表示する
  version          バージョンを表示する

オプション:
  -env <path>   設定ファイル（既定: .env）
  -dry-run      送らずに「送り先: 内容」を表示する
`

// Options は全コマンド共通のオプション。
type Options struct {
	EnvPath string
	DryRun  bool
}

// Command は 1 つのサブコマンド。
type Command struct {
	Name string
	Args []string
	Opts Options
}

// Handler はサブコマンドを実行する関数。
type Handler func(cmd Command, stdout, stderr io.Writer) error

// ErrNotImplemented はまだ実装していないコマンドを表す。
var ErrNotImplemented = errors.New("まだ実装されていません")

// knownCommands はサブコマンドと、それを実装する Issue 番号（未実装の案内に使う）。
var knownCommands = map[string]int{
	"run":          12,
	"once":         12,
	"preview":      7,
	"test":         16,
	"quota":        15,
	"token":        5,
	"token-url":    5,
	"token-status": 23,
}

// Parse は引数を解釈する。
func Parse(args []string, stderr io.Writer) (Command, error) {
	fs := flag.NewFlagSet("kadai-bot", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	var o Options
	fs.StringVar(&o.EnvPath, "env", ".env", "設定ファイル")
	fs.BoolVar(&o.DryRun, "dry-run", false, "送らずに表示する")
	if err := fs.Parse(args); err != nil {
		return Command{}, err
	}
	rest := fs.Args()
	name := "run"
	if len(rest) > 0 {
		name, rest = rest[0], rest[1:]
	}
	if name != "version" {
		if _, ok := knownCommands[name]; !ok {
			fs.Usage()
			return Command{}, fmt.Errorf("不明なコマンド: %s", name)
		}
	}
	return Command{Name: name, Args: rest, Opts: o}, nil
}

// Run は引数を解釈して handlers から該当するコマンドを実行し、終了コードを返す。
// handlers に無いコマンドは「未実装」として扱う。
func Run(args []string, handlers map[string]Handler, stdout, stderr io.Writer) int {
	cmd, err := Parse(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		fmt.Fprintln(stderr, err)
		return ExitUsage
	}
	if cmd.Name == "version" {
		fmt.Fprintln(stdout, "kadai-bot", Version)
		return ExitOK
	}
	h, ok := handlers[cmd.Name]
	if !ok {
		fmt.Fprintf(stderr, "%s: %v（Issue #%d で実装予定）\n", cmd.Name, ErrNotImplemented, knownCommands[cmd.Name])
		return ExitNotImplYet
	}
	if err := h(cmd, stdout, stderr); err != nil {
		fmt.Fprintln(stderr, "エラー:", err)
		return ExitError
	}
	return ExitOK
}
