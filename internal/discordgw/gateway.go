package discordgw

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"
)

// DefaultGatewayURL は Discord の Gateway。
const DefaultGatewayURL = "wss://gateway.discord.gg/?v=10&encoding=json"

// Intents（https://discord.com/developers/docs/events/gateway#gateway-intents）
const (
	IntentGuildMessages  = 1 << 9
	IntentMessageContent = 1 << 15
)

// Gateway のオペコード
const (
	gwDispatch       = 0
	gwHeartbeat      = 1
	gwIdentify       = 2
	gwReconnect      = 7
	gwInvalidSession = 9
	gwHello          = 10
	gwHeartbeatACK   = 11
)

// User は送信者。
type User struct {
	ID  string `json:"id"`
	Bot bool   `json:"bot"`
}

// Message は受け取ったメッセージ（MESSAGE_CREATE、使う項目だけ）。
type Message struct {
	ID               string `json:"id"`
	ChannelID        string `json:"channel_id"`
	Content          string `json:"content"`
	Author           User   `json:"author"`
	MessageReference *struct {
		MessageID string `json:"message_id"`
	} `json:"message_reference"`
}

// ErrFatal は再接続しても直らないエラー（トークンの誤り、Intent が無効など）。
var ErrFatal = errors.New("Discord に接続できません")

// Gateway は Discord と常時つながり、メッセージを受け取る。
type Gateway struct {
	Token     string
	Intents   int
	URL       string
	Dial      Dialer
	OnMessage func(Message)
	OnReady   func(botUserID string)
	Log       *slog.Logger
}

type payload struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d,omitempty"`
	S  *int64          `json:"s,omitempty"`
	T  string          `json:"t,omitempty"`
}

// Run は ctx が終わるまで接続を保つ。切れたら待ってからつなぎ直す。直らないエラーなら返す。
func (g *Gateway) Run(ctx context.Context) error {
	backoff := 2 * time.Second
	for {
		started := time.Now()
		err := g.session(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, ErrFatal) {
			return err
		}
		if time.Since(started) > time.Minute {
			backoff = 2 * time.Second // しばらく安定していたら待ち時間を戻す
		}
		g.logger().Warn("Discord との接続が切れました。つなぎ直します", "err", err, "待ち時間", backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 2*time.Minute)
	}
}

// session は 1 回分の接続。切れたら理由を返す。
func (g *Gateway) session(ctx context.Context) error {
	url := g.URL
	if url == "" {
		url = DefaultGatewayURL
	}
	dctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	conn, err := Dial(dctx, url, g.Dial)
	cancel()
	if err != nil {
		return err
	}
	defer conn.Close(1000)

	// 1. Hello を受け取る
	conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	var hello struct {
		HeartbeatInterval int `json:"heartbeat_interval"`
	}
	p, err := readPayload(conn)
	if err != nil {
		return err
	}
	if p.Op != gwHello || json.Unmarshal(p.D, &hello) != nil || hello.HeartbeatInterval <= 0 {
		return fmt.Errorf("Discord から Hello が来ませんでした（op %d）", p.Op)
	}
	interval := time.Duration(hello.HeartbeatInterval) * time.Millisecond

	// 2. ログイン（Identify）
	identify, _ := json.Marshal(map[string]any{"op": gwIdentify, "d": map[string]any{
		"token":      g.Token,
		"intents":    g.Intents,
		"properties": map[string]string{"os": "linux", "browser": "kadai-bot", "device": "kadai-bot"},
	}})
	if err := conn.WriteText(identify); err != nil {
		return err
	}

	// 3. ハートビート（決まった間隔で「生きてるよ」を送る。応答が来なければ切れたとみなす）
	var mu sync.Mutex
	var seq *int64
	acked := true
	hbCtx, stopHB := context.WithCancel(ctx)
	defer stopHB()
	sendHB := func() error {
		mu.Lock()
		b, _ := json.Marshal(map[string]any{"op": gwHeartbeat, "d": seq})
		acked = false
		mu.Unlock()
		return conn.WriteText(b)
	}
	hbErr := make(chan error, 1)
	go func() {
		t := time.NewTimer(time.Duration(rand.Float64() * float64(interval)))
		defer t.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-t.C:
			}
			mu.Lock()
			ok := acked
			mu.Unlock()
			if !ok {
				hbErr <- errors.New("ハートビートの応答がありません")
				conn.Close(4000) // 読み取りを止める
				return
			}
			if err := sendHB(); err != nil {
				hbErr <- err
				return
			}
			t.Reset(interval)
		}
	}()
	go func() { // ctx が終わったら接続を閉じて読み取りを止める
		<-hbCtx.Done()
		conn.Close(1000)
	}()

	// 4. 受け取り続ける
	for {
		conn.SetReadDeadline(time.Now().Add(interval + 30*time.Second))
		p, err := readPayload(conn)
		if err != nil {
			select {
			case e := <-hbErr:
				return e
			default:
			}
			var ce *ErrClosed
			if errors.As(err, &ce) {
				return closeError(ce.Code)
			}
			return err
		}
		if p.S != nil {
			mu.Lock()
			seq = p.S
			mu.Unlock()
		}
		switch p.Op {
		case gwHeartbeatACK:
			mu.Lock()
			acked = true
			mu.Unlock()
		case gwHeartbeat:
			if err := sendHB(); err != nil {
				return err
			}
		case gwReconnect:
			return errors.New("Discord から再接続を求められました")
		case gwInvalidSession:
			time.Sleep(time.Duration(1+rand.IntN(4)) * time.Second)
			return errors.New("セッションが無効になりました")
		case gwDispatch:
			g.dispatch(p)
		}
	}
}

func (g *Gateway) dispatch(p payload) {
	switch p.T {
	case "READY":
		var r struct {
			User User `json:"user"`
		}
		json.Unmarshal(p.D, &r)
		g.logger().Info("Discord に接続しました")
		if g.OnReady != nil {
			g.OnReady(r.User.ID)
		}
	case "MESSAGE_CREATE":
		var m Message
		if json.Unmarshal(p.D, &m) == nil && g.OnMessage != nil {
			g.OnMessage(m)
		}
	}
}

func readPayload(c *Conn) (payload, error) {
	b, err := c.ReadMessage()
	if err != nil {
		return payload{}, err
	}
	var p payload
	if err := json.Unmarshal(b, &p); err != nil {
		return payload{}, fmt.Errorf("Discord の応答を読めません: %w", err)
	}
	return p, nil
}

// closeError は Discord が接続を閉じた理由を説明する。直らないものは ErrFatal を包む。
// https://discord.com/developers/docs/topics/opcodes-and-status-codes#gateway-gateway-close-event-codes
func closeError(code int) error {
	switch code {
	case 4004:
		return fmt.Errorf("%w: Bot のトークンが正しくありません（DISCORD_BOT_TOKEN を確認してください）", ErrFatal)
	case 4013, 4014:
		return fmt.Errorf("%w: Bot の設定で「Message Content Intent」がオンになっていません（Developer Portal → Bot）", ErrFatal)
	case 4010, 4011, 4012:
		return fmt.Errorf("%w: Discord の接続設定の誤りです（%d）", ErrFatal, code)
	}
	return &ErrClosed{Code: code}
}

func (g *Gateway) logger() *slog.Logger {
	if g.Log != nil {
		return g.Log
	}
	return slog.Default()
}
