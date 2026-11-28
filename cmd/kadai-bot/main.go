// kadai-bot は HOPE の未提出の課題を、締切前に LINE と Discord へ知らせる。
package main

import (
	"os"
	_ "time/tzdata" // distroless などタイムゾーン情報が無い環境でも Asia/Tokyo を使えるようにする

	"github.com/molk7i/kadai-bot/internal/cli"
)

func main() {
	// 各コマンドは Issue ごとに実装して、ここに登録していく。
	handlers := map[string]cli.Handler{}
	os.Exit(cli.Run(os.Args[1:], handlers, os.Stdout, os.Stderr))
}
