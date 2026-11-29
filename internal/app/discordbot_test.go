package app

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/command"
	"github.com/molk7i/kadai-bot/internal/discordgw"
	"github.com/molk7i/kadai-bot/internal/store"
)

type sent struct {
	channel, content, replyTo string
	mention                   []string
}

type fakeMessenger struct {
	mu   sync.Mutex
	sent []sent
	done chan struct{}
}

func (f *fakeMessenger) Send(_ context.Context, ch, content, replyTo string, mention []string) (string, error) {
	f.mu.Lock()
	f.sent = append(f.sent, sent{ch, content, replyTo, mention})
	f.mu.Unlock()
	if f.done != nil {
		f.done <- struct{}{}
	}
	return "id", nil
}

func TestDiscordBotOnMessage(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "state.json"))
	m := &fakeMessenger{done: make(chan struct{}, 4)}
	b := &DiscordBot{REST: m, ChannelID: "c1", Log: quietLog(),
		Handler: &command.Handler{Store: st, Location: time.UTC, Now: time.Now}}

	b.OnMessage(discordgw.Message{ID: "x", ChannelID: "other", Content: "ヘルプ", Author: discordgw.User{ID: "u"}})
	b.OnMessage(discordgw.Message{ID: "y", ChannelID: "c1", Content: "ヘルプ", Author: discordgw.User{ID: "bot", Bot: true}})
	b.OnMessage(discordgw.Message{ID: "z", ChannelID: "c1", Content: "ヘルプ", Author: discordgw.User{ID: "u"}})
	select {
	case <-m.done:
	case <-time.After(2 * time.Second):
		t.Fatal("返事がない")
	}
	time.Sleep(50 * time.Millisecond)
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sent) != 1 || m.sent[0].replyTo != "z" || !strings.Contains(m.sent[0].content, "使い方") {
		t.Errorf("指定チャンネルの人のメッセージにだけ返信: %+v", m.sent)
	}
}

func TestReminderPosterMentions(t *testing.T) {
	m := &fakeMessenger{}
	post := ReminderPoster(m, []string{"u9"})
	post(context.Background(), store.Reminder{UserID: "u1", ChannelID: "c1"}, "⏰ リマインド: 洗濯")
	s := m.sent[0]
	if s.channel != "c1" || !strings.HasPrefix(s.content, "<@u1> <@u9> ⏰") || len(s.mention) != 2 {
		t.Errorf("sent = %+v", s)
	}
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
