// kadai-bot は HOPE の未提出の課題を、締切前に LINE と Discord へ知らせる。
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata" // distroless などタイムゾーン情報が無い環境でも Asia/Tokyo を使えるようにする

	"github.com/molk7i/kadai-bot/internal/app"
	"github.com/molk7i/kadai-bot/internal/cli"
	"github.com/molk7i/kadai-bot/internal/config"
	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/notify/line"
	"github.com/molk7i/kadai-bot/internal/store"
	"github.com/molk7i/kadai-bot/internal/token"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 各コマンドは Issue ごとに実装して、ここに登録していく。
	handlers := map[string]cli.Handler{
		"token": withConfig(func(cfg *config.Config, c cli.Command, out, errw io.Writer) error {
			return runToken(ctx, cfg, c, out, errw)
		}),
		"token-url": withConfig(runTokenURL),
		"preview": withConfig(func(cfg *config.Config, _ cli.Command, out, _ io.Writer) error {
			return runPreview(ctx, cfg, out)
		}),
		"run": withConfig(func(cfg *config.Config, c cli.Command, out, errw io.Writer) error {
			return runService(ctx, cfg, c, out, false)
		}),
		"test": withConfig(func(cfg *config.Config, c cli.Command, out, _ io.Writer) error {
			target := "all"
			if len(c.Args) > 0 {
				target = c.Args[0]
			}
			return app.SendTest(ctx, app.Senders(cfg), target, time.Now(), cfg.Location, out)
		}),
		"quota": withConfig(func(cfg *config.Config, _ cli.Command, out, _ io.Writer) error {
			if !cfg.LINE.Enabled() {
				return fmt.Errorf("LINE が設定されていません（LINE_CHANNEL_ACCESS_TOKEN と LINE_TO）")
			}
			st, err := store.Open(filepath.Join(cfg.DataDir, "state.json"))
			if err != nil {
				return err
			}
			return app.ShowQuota(ctx, line.NewClient(cfg.LINE.AccessToken), st, cfg.Location, time.Now(), out)
		}),
		"token-status": withConfig(func(cfg *config.Config, _ cli.Command, out, _ io.Writer) error {
			st, err := store.Open(filepath.Join(cfg.DataDir, "state.json"))
			if err != nil {
				return err
			}
			tf := token.File{Path: cfg.HopeTokenFile}
			status, err := (&app.TokenWatch{File: tf, Store: st, Location: cfg.Location}).Status()
			if err != nil {
				return err
			}
			app.PrintTokenStatus(status, tf.Path, cfg.Location, time.Now(), out)
			return nil
		}),
		"once": withConfig(func(cfg *config.Config, c cli.Command, out, errw io.Writer) error {
			return runService(ctx, cfg, c, out, true)
		}),
	}
	os.Exit(cli.Run(os.Args[1:], handlers, os.Stdout, os.Stderr))
}

// withConfig は .env と環境変数から設定を読んでからコマンドを実行する。
func withConfig(fn func(cfg *config.Config, c cli.Command, out, errw io.Writer) error) cli.Handler {
	return func(c cli.Command, out, errw io.Writer) error {
		if err := config.LoadDotEnv(c.Opts.EnvPath); err != nil {
			return fmt.Errorf("%s を読めません: %w", c.Opts.EnvPath, err)
		}
		cfg, err := config.Load(nil)
		if err != nil {
			return err
		}
		return fn(cfg, c, out, errw)
	}
}

func tokenCmd(cfg *config.Config) *app.TokenCmd {
	return &app.TokenCmd{
		SiteURL: cfg.MoodleURL,
		File:    token.File{Path: cfg.HopeTokenFile},
		Verify:  app.HOPEVerifier(cfg.MoodleURL),
		Now:     time.Now,
	}
}

func runToken(ctx context.Context, cfg *config.Config, c cli.Command, out, errw io.Writer) error {
	tc := tokenCmd(cfg)
	stdin := false
	for _, a := range c.Args {
		switch a {
		case "--stdin", "-stdin":
			stdin = true
		case "--strict", "-strict":
			tc.Strict = true
		default:
			return fmt.Errorf("token: 不明な引数 %q（使えるのは --stdin と --strict です）", a)
		}
	}
	if stdin {
		return tc.FromStdin(ctx, os.Stdin, out, errw)
	}
	return tc.Interactive(ctx, os.Stdin, out, errw)
}

func runTokenURL(cfg *config.Config, _ cli.Command, out, _ io.Writer) error {
	u, err := tokenCmd(cfg).NewLaunchURL()
	if err != nil {
		return err
	}
	fmt.Fprintln(out, u)
	return nil
}

func runPreview(ctx context.Context, cfg *config.Config, out io.Writer) error {
	tf := token.File{Path: cfg.HopeTokenFile}
	client := hope.New(cfg.MoodleURL, tf.Provider(cfg.MoodleToken))
	return app.Preview(ctx, client, cfg.TargetModules, cfg.Location, time.Now(), out)
}

// runService は常駐（run）または 1 回だけ（once）確認・通知する。
func runService(ctx context.Context, cfg *config.Config, c cli.Command, out io.Writer, once bool) error {
	dry := c.Opts.DryRun
	if !dry {
		if err := cfg.RequireNotifier(); err != nil {
			return err
		}
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	r, cleanup, err := app.Build(cfg, dry, out, log)
	if err != nil {
		return err
	}
	defer cleanup()
	if dry {
		fmt.Fprintln(out, "-dry-run: 実際には送りません。状態ファイルも変更しません。")
	}
	log.Info("起動しました", "設定", cfg.Summary(), "once", once, "dry-run", dry)
	if once {
		r.Cycle(ctx)
		return nil
	}
	return r.Run(ctx)
}
