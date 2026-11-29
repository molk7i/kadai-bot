// Package discordgw は Discord の Gateway（WebSocket）と REST API を、標準ライブラリだけで扱う。
// 使うのはテキストメッセージの受信と送信だけなので、必要な部分だけを実装している。
package discordgw

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// WebSocket のオペコード（RFC 6455）
const (
	opContinuation = 0x0
	opText         = 0x1
	opBinary       = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xA
)

// maxMessage は受け取るメッセージの上限（Discord の READY は大きいことがある）。
const maxMessage = 16 << 20

// ErrClosed は相手が接続を閉じたとき。Code は閉じた理由の番号。
type ErrClosed struct{ Code int }

func (e *ErrClosed) Error() string {
	return fmt.Sprintf("WebSocket が閉じられました（%d）", e.Code)
}

// Conn は WebSocket のクライアント側の接続。
type Conn struct {
	conn net.Conn
	br   *bufio.Reader
	wmu  sync.Mutex
}

// Dialer は接続のしかた（テストで差し替える）。
type Dialer func(ctx context.Context, network, addr string) (net.Conn, error)

// Dial は ws:// または wss:// の URL に接続する。
func Dial(ctx context.Context, rawURL string, dial Dialer) (*Conn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	host := u.Host
	if u.Port() == "" {
		if u.Scheme == "wss" {
			host += ":443"
		} else {
			host += ":80"
		}
	}
	if dial == nil {
		d := &net.Dialer{Timeout: 15 * time.Second}
		dial = d.DialContext
	}
	nc, err := dial(ctx, "tcp", host)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "wss" {
		tc := tls.Client(nc, &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12})
		if err := tc.HandshakeContext(ctx); err != nil {
			nc.Close()
			return nil, err
		}
		nc = tc
	}

	keyBytes := make([]byte, 16)
	rand.Read(keyBytes)
	key := base64.StdEncoding.EncodeToString(keyBytes)
	path := u.RequestURI()
	req := "GET " + path + " HTTP/1.1\r\n" +
		"Host: " + u.Host + "\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + key + "\r\n" +
		"Sec-WebSocket-Version: 13\r\n" +
		"User-Agent: kadai-bot\r\n\r\n"
	if dl, ok := ctx.Deadline(); ok {
		nc.SetDeadline(dl)
	}
	if _, err := io.WriteString(nc, req); err != nil {
		nc.Close()
		return nil, err
	}
	br := bufio.NewReader(nc)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		nc.Close()
		return nil, err
	}
	resp.Body.Close()
	want := acceptKey(key)
	if resp.StatusCode != http.StatusSwitchingProtocols ||
		!strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") ||
		resp.Header.Get("Sec-WebSocket-Accept") != want {
		nc.Close()
		return nil, fmt.Errorf("WebSocket の接続に失敗しました（HTTP %d）", resp.StatusCode)
	}
	nc.SetDeadline(time.Time{})
	return &Conn{conn: nc, br: br}, nil
}

func acceptKey(key string) string {
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(h[:])
}

// ReadMessage は次のテキスト（またはバイナリ）メッセージを返す。ping には自動で pong を返す。
func (c *Conn) ReadMessage() ([]byte, error) {
	var msg []byte
	for {
		fin, op, payload, err := c.readFrame()
		if err != nil {
			return nil, err
		}
		switch op {
		case opPing:
			if err := c.writeFrame(opPong, payload); err != nil {
				return nil, err
			}
			continue
		case opPong:
			continue
		case opClose:
			code := 1005
			if len(payload) >= 2 {
				code = int(binary.BigEndian.Uint16(payload[:2]))
			}
			c.writeFrame(opClose, payload[:min(2, len(payload))])
			return nil, &ErrClosed{Code: code}
		case opText, opBinary, opContinuation:
			msg = append(msg, payload...)
			if len(msg) > maxMessage {
				return nil, errors.New("WebSocket のメッセージが大きすぎます")
			}
			if fin {
				return msg, nil
			}
		default:
			return nil, fmt.Errorf("不明な WebSocket のオペコード %d", op)
		}
	}
}

func (c *Conn) readFrame() (fin bool, op byte, payload []byte, err error) {
	var h [2]byte
	if _, err = io.ReadFull(c.br, h[:]); err != nil {
		return
	}
	fin = h[0]&0x80 != 0
	op = h[0] & 0x0F
	masked := h[1]&0x80 != 0
	n := uint64(h[1] & 0x7F)
	switch n {
	case 126:
		var b [2]byte
		if _, err = io.ReadFull(c.br, b[:]); err != nil {
			return
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err = io.ReadFull(c.br, b[:]); err != nil {
			return
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if n > maxMessage {
		err = errors.New("WebSocket のフレームが大きすぎます")
		return
	}
	var mask [4]byte
	if masked {
		if _, err = io.ReadFull(c.br, mask[:]); err != nil {
			return
		}
	}
	payload = make([]byte, n)
	if _, err = io.ReadFull(c.br, payload); err != nil {
		return
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return
}

// WriteText はテキストメッセージを送る。複数のゴルーチンから呼んでよい。
func (c *Conn) WriteText(b []byte) error { return c.writeFrame(opText, b) }

// writeFrame はクライアントのフレーム（必ずマスクする）を送る。
func (c *Conn) writeFrame(op byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	buf := make([]byte, 0, len(payload)+14)
	buf = append(buf, 0x80|op)
	switch n := len(payload); {
	case n < 126:
		buf = append(buf, 0x80|byte(n))
	case n <= 0xFFFF:
		buf = append(buf, 0x80|126, byte(n>>8), byte(n))
	default:
		buf = append(buf, 0x80|127)
		buf = binary.BigEndian.AppendUint64(buf, uint64(n))
	}
	var mask [4]byte
	rand.Read(mask[:])
	buf = append(buf, mask[:]...)
	for i, b := range payload {
		buf = append(buf, b^mask[i%4])
	}
	c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err := c.conn.Write(buf)
	return err
}

// Close は接続を閉じる（code は閉じる理由。1000 は正常終了）。
func (c *Conn) Close(code int) error {
	payload := binary.BigEndian.AppendUint16(nil, uint16(code))
	c.writeFrame(opClose, payload)
	return c.conn.Close()
}

// SetReadDeadline は読み取りの期限を設定する（ハートビートが途絶えたことを検知するため）。
func (c *Conn) SetReadDeadline(t time.Time) error { return c.conn.SetReadDeadline(t) }
