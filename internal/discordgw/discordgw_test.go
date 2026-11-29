package discordgw

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeGateway は偽の Discord Gateway（WebSocket サーバー）。
type fakeGateway struct {
	t         *testing.T
	interval  int
	onConnect func(s *serverConn)
	mu        sync.Mutex
	received  []map[string]any
	conns     int
}

type serverConn struct {
	net.Conn
	br *bufio.Reader
	mu sync.Mutex
}

func (f *fakeGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Upgrade") != "websocket" || r.Header.Get("Sec-WebSocket-Version") != "13" {
		w.WriteHeader(400)
		return
	}
	nc, brw, _ := w.(http.Hijacker).Hijack()
	io.WriteString(nc, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+
		acceptKey(r.Header.Get("Sec-WebSocket-Key"))+"\r\n\r\n")
	s := &serverConn{Conn: nc, br: brw.Reader}
	f.mu.Lock()
	f.conns++
	f.mu.Unlock()
	s.sendJSON(map[string]any{"op": 10, "d": map[string]any{"heartbeat_interval": f.interval}})
	go func() {
		for {
			op, b, err := s.read()
			if err != nil || op == opClose {
				nc.Close()
				return
			}
			var m map[string]any
			json.Unmarshal(b, &m)
			f.mu.Lock()
			f.received = append(f.received, m)
			f.mu.Unlock()
			if m["op"] == float64(1) {
				s.sendJSON(map[string]any{"op": 11})
			}
			if m["op"] == float64(2) && f.onConnect != nil {
				f.onConnect(s)
			}
		}
	}()
}

func (s *serverConn) write(op byte, p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := []byte{0x80 | op}
	switch {
	case len(p) < 126:
		h = append(h, byte(len(p)))
	case len(p) <= 0xFFFF:
		h = append(h, 126, byte(len(p)>>8), byte(len(p)))
	default:
		h = append(h, 127)
		h = binary.BigEndian.AppendUint64(h, uint64(len(p)))
	}
	s.Conn.Write(append(h, p...))
}

func (s *serverConn) sendJSON(v any) { b, _ := json.Marshal(v); s.write(opText, b) }

func (s *serverConn) read() (byte, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(s.br, h[:]); err != nil {
		return 0, nil, err
	}
	if h[1]&0x80 == 0 {
		return 0, nil, errors.New("クライアントのフレームはマスクされているはず")
	}
	n := int(h[1] & 0x7F)
	if n == 126 {
		var b [2]byte
		io.ReadFull(s.br, b[:])
		n = int(binary.BigEndian.Uint16(b[:]))
	} else if n == 127 {
		var b [8]byte
		io.ReadFull(s.br, b[:])
		n = int(binary.BigEndian.Uint64(b[:]))
	}
	var mask [4]byte
	io.ReadFull(s.br, mask[:])
	p := make([]byte, n)
	io.ReadFull(s.br, p)
	for i := range p {
		p[i] ^= mask[i%4]
	}
	return h[0] & 0x0F, p, nil
}

func (f *fakeGateway) ops() []float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []float64
	for _, m := range f.received {
		out = append(out, m["op"].(float64))
	}
	return out
}

func wsURL(srv *httptest.Server) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/?v=10&encoding=json"
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestGatewayIdentifyMessagesAndHeartbeat(t *testing.T) {
	f := &fakeGateway{t: t, interval: 50}
	f.onConnect = func(s *serverConn) {
		s.sendJSON(map[string]any{"op": 0, "s": 1, "t": "READY", "d": map[string]any{"user": map[string]any{"id": "bot-1"}}})
		s.sendJSON(map[string]any{"op": 0, "s": 2, "t": "MESSAGE_CREATE", "d": map[string]any{
			"id": "m1", "channel_id": "c1", "content": "明日9時にレポート" + strings.Repeat("。", 100),
			"author": map[string]any{"id": "u1"}, "message_reference": map[string]any{"message_id": "m0"}}})
	}
	srv := httptest.NewServer(f)
	defer srv.Close()

	got := make(chan Message, 1)
	ready := make(chan string, 1)
	g := &Gateway{Token: "tok", Intents: IntentGuildMessages | IntentMessageContent, URL: wsURL(srv), Log: quiet(),
		OnMessage: func(m Message) { got <- m }, OnReady: func(id string) { ready <- id }}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- g.Run(ctx) }()

	if id := <-ready; id != "bot-1" {
		t.Errorf("READY: %s", id)
	}
	m := <-got
	if m.ID != "m1" || m.ChannelID != "c1" || m.Author.ID != "u1" || !strings.HasPrefix(m.Content, "明日9時") || m.MessageReference.MessageID != "m0" {
		t.Errorf("message = %+v", m)
	}
	time.Sleep(200 * time.Millisecond) // ハートビートが何回か送られる
	cancel()
	if err := <-done; err != nil {
		t.Errorf("止めたら nil: %v", err)
	}
	ops := f.ops()
	if len(ops) < 3 || ops[0] != 2 {
		t.Fatalf("最初に Identify、そのあとハートビート: %v", ops)
	}
	f.mu.Lock()
	d := f.received[0]["d"].(map[string]any)
	f.mu.Unlock()
	if d["token"] != "tok" || d["intents"] != float64(IntentGuildMessages|IntentMessageContent) {
		t.Errorf("identify = %v", d)
	}
}

func TestGatewayReconnects(t *testing.T) {
	f := &fakeGateway{t: t, interval: 1000}
	first := true
	f.onConnect = func(s *serverConn) {
		if first {
			first = false
			s.sendJSON(map[string]any{"op": 7}) // 再接続して
			return
		}
		s.sendJSON(map[string]any{"op": 0, "s": 1, "t": "READY", "d": map[string]any{"user": map[string]any{"id": "b"}}})
	}
	srv := httptest.NewServer(f)
	defer srv.Close()
	ready := make(chan struct{}, 1)
	g := &Gateway{Token: "t", URL: wsURL(srv), Log: quiet(), OnReady: func(string) { ready <- struct{}{} }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go g.Run(ctx)
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
		t.Fatal("つなぎ直して READY になるはず")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.conns < 2 {
		t.Errorf("接続回数 %d", f.conns)
	}
}

func TestGatewayFatalClose(t *testing.T) {
	for code, want := range map[int]string{4004: "トークン", 4014: "Message Content Intent"} {
		f := &fakeGateway{t: t, interval: 1000}
		f.onConnect = func(s *serverConn) {
			s.write(opClose, binary.BigEndian.AppendUint16(nil, uint16(code)))
		}
		srv := httptest.NewServer(f)
		g := &Gateway{Token: "bad", URL: wsURL(srv), Log: quiet()}
		err := g.Run(context.Background())
		srv.Close()
		if !errors.Is(err, ErrFatal) || !strings.Contains(err.Error(), want) {
			t.Errorf("%d: %v", code, err)
		}
	}
}

func TestDialRejectsBadHandshake(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()
	if _, err := Dial(context.Background(), wsURL(srv), nil); err == nil {
		t.Error("101 でなければエラー")
	}
}

func TestREST(t *testing.T) {
	var got map[string]any
	var auth string
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(429)
			io.WriteString(w, `{"retry_after":0.01}`)
			return
		}
		auth = r.Header.Get("Authorization")
		json.NewDecoder(r.Body).Decode(&got)
		if r.URL.Path != "/channels/c1/messages" {
			t.Errorf("path = %s", r.URL.Path)
		}
		io.WriteString(w, `{"id":"sent-1"}`)
	}))
	defer srv.Close()
	r := NewREST("tok")
	r.BaseURL = srv.URL
	slept := time.Duration(0)
	r.Sleep = func(d time.Duration) { slept = d }
	id, err := r.Send(context.Background(), "c1", "こんにちは", "m0", []string{"u1"})
	if err != nil || id != "sent-1" || auth != "Bot tok" || slept != 10*time.Millisecond {
		t.Fatalf("id=%s err=%v auth=%s slept=%s", id, err, auth, slept)
	}
	am := got["allowed_mentions"].(map[string]any)
	if got["content"] != "こんにちは" || len(am["parse"].([]any)) != 0 || am["users"].([]any)[0] != "u1" ||
		got["message_reference"].(map[string]any)["message_id"] != "m0" {
		t.Errorf("body = %v", got)
	}
}

func TestRESTForbidden(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) }))
	defer srv.Close()
	r := NewREST("tok")
	r.BaseURL = srv.URL
	if _, err := r.Send(context.Background(), "c", "x", "", nil); err == nil || !strings.Contains(err.Error(), "権限") {
		t.Errorf("err = %v", err)
	}
}
