package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/molk7i/kadai-bot/internal/command"
	"github.com/molk7i/kadai-bot/internal/config"
	"github.com/molk7i/kadai-bot/internal/discordgw"
	"github.com/molk7i/kadai-bot/internal/remind"
	"github.com/molk7i/kadai-bot/internal/store"
)

// Messenger はメッセージを送る（discordgw.REST が満たす）。
type Messenger interface {
	Send(ctx context.Context, channelID, content, replyTo string, mention []string) (string, error)
}

// DiscordBot は指定チャンネルのメッセージに返事をする（FR-41〜44）。
type DiscordBot struct {
	Gateway   *discordgw.Gateway
	REST      Messenger
	Handler   *command.Handler
	ChannelID string
	Log       *slog.Logger
}

// NewDiscordBot は設定から Bot を作る。
func NewDiscordBot(cfg *config.Config, st *store.Store, rest Messenger, now func() time.Time, log *slog.Logger) *DiscordBot {
	b := &DiscordBot{
		REST:      rest,
		Handler:   &command.Handler{Store: st, Location: cfg.Location, Now: now},
		ChannelID: cfg.Discord.RemindChannelID,
		Log:       log,
	}
	b.Gateway = &discordgw.Gateway{
		Token:     cfg.Discord.BotToken,
		Intents:   discordgw.IntentGuildMessages | discordgw.IntentMessageContent,
		OnMessage: b.OnMessage,
		Log:       log,
	}
	return b
}

// Run は Discord とつながり続ける。直らないエラー（トークンの誤りなど）ならログに出して止まる（通知は続く）。
func (b *DiscordBot) Run(ctx context.Context) {
	if err := b.Gateway.Run(ctx); err != nil {
		b.Log.Error("Discord Bot を止めました（通知は続けます）", "err", err)
	}
}

// OnMessage は届いたメッセージを処理する。受信を止めないよう、別のゴルーチンで返事をする。
func (b *DiscordBot) OnMessage(m discordgw.Message) {
	if m.Author.Bot || m.ChannelID != b.ChannelID {
		return
	}
	req := command.Request{Source: "discord", UserID: m.Author.ID, ChannelID: m.ChannelID, Text: m.Content}
	if m.MessageReference != nil {
		req.ReplyTo = m.MessageReference.MessageID
	}
	go b.respond(m.ID, req)
}

func (b *DiscordBot) respond(messageID string, req command.Request) {
	resp, ok := b.Handler.Handle(req)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := b.REST.Send(ctx, req.ChannelID, resp.Text, messageID, nil); err != nil {
		b.Log.Warn("Discord に返事を送れませんでした", "err", err)
		return
	}
	for _, extra := range resp.Extra {
		if _, err := b.REST.Send(ctx, req.ChannelID, extra, "", nil); err != nil {
			b.Log.Warn("Discord に続きを送れませんでした", "err", err)
			return
		}
	}
}

// ReminderPoster はリマインドを予約した人にメンションして送る。
func ReminderPoster(rest Messenger, extraMentions []string) remind.Poster {
	return func(ctx context.Context, r store.Reminder, text string) (string, error) {
		mentions := append([]string{r.UserID}, extraMentions...)
		prefix := ""
		for _, u := range mentions {
			prefix += "<@" + u + "> "
		}
		return rest.Send(ctx, r.ChannelID, prefix+text, "", mentions)
	}
}
