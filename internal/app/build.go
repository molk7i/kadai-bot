package app

import (
	"io"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/molk7i/kadai-bot/internal/config"
	"github.com/molk7i/kadai-bot/internal/fetch"
	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/judge"
	"github.com/molk7i/kadai-bot/internal/notify"
	"github.com/molk7i/kadai-bot/internal/notify/discord"
	"github.com/molk7i/kadai-bot/internal/notify/line"
	"github.com/molk7i/kadai-bot/internal/store"
	"github.com/molk7i/kadai-bot/internal/token"
)

// Senders は設定されている送り先の部品を返す（test コマンド用）。
func Senders(cfg *config.Config) []notify.Sender {
	var out []notify.Sender
	if cfg.Discord.Enabled() {
		out = append(out, discord.New(cfg.Discord.WebhookURL))
	}
	if cfg.LINE.Enabled() {
		out = append(out, &line.Direct{Client: line.NewClient(cfg.LINE.AccessToken), To: cfg.LINE.To})
	}
	return out
}

// Build は設定から Runner を組み立てる。dryRun なら送らずに out に表示し、状態ファイルのコピーを使う。
func Build(cfg *config.Config, dryRun bool, out io.Writer, log *slog.Logger) (r *Runner, cleanup func(), err error) {
	statePath := filepath.Join(cfg.DataDir, "state.json")
	var st *store.Store
	cleanup = func() {}
	if dryRun {
		st, cleanup, err = store.OpenCopy(statePath)
	} else {
		st, err = store.Open(statePath)
	}
	if err != nil {
		return nil, nil, err
	}

	tf := token.File{Path: cfg.HopeTokenFile}
	client := hope.New(cfg.MoodleURL, tf.Provider(cfg.MoodleToken))
	now := time.Now

	router := &notify.Router{Store: st, Now: now}
	if dryRun {
		router.Routes = append(router.Routes,
			notify.Route{Sender: &notify.DryRun{Dest: notify.Discord, Out: out}, Events: cfg.Discord.Events})
		if cfg.LINE.Enabled() {
			router.Routes = append(router.Routes,
				notify.Route{Sender: &notify.DryRun{Dest: notify.LINE, Out: out}, Events: cfg.LINE.Events})
		}
	} else {
		if cfg.Discord.Enabled() {
			router.Routes = append(router.Routes,
				notify.Route{Sender: discord.New(cfg.Discord.WebhookURL), Events: cfg.Discord.Events})
		}
		if cfg.LINE.Enabled() {
			router.Routes = append(router.Routes, notify.Route{
				Sender: &line.Sender{Client: line.NewClient(cfg.LINE.AccessToken), To: cfg.LINE.To, Store: st, Now: now},
				Events: cfg.LINE.Events,
			})
		}
	}

	r = &Runner{
		Fetcher: &fetch.Fetcher{Source: client, Store: st, TokenFile: tf, Modules: cfg.TargetModules, Now: now},
		Judge: &judge.Judge{
			Store: st, Router: router, Checker: client,
			Thresholds: cfg.RemindBefore, Location: cfg.Location, Now: now, Log: log,
			MorningAt: cfg.DigestTime, NightAt: cfg.NightTime,
		},
		Router:        router,
		Store:         st,
		FetchInterval: cfg.FetchInterval,
		Now:           now,
		Log:           log,
	}
	r.Setup()
	return r, cleanup, nil
}
