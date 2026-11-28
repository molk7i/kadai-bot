package app

import (
	"bytes"
	"io"
	"regexp"
	"sync"
	"testing"
	"time"
)

// ioPipe は Interactive の標準入力の代わり。
func ioPipe() (*io.PipeReader, *io.PipeWriter) { return io.Pipe() }

// syncBuffer は別のゴルーチンから書かれても安全に読めるバッファ。
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func (s *syncBuffer) Len() int { return len(s.String()) }

var launchRe = regexp.MustCompile(`https://\S+launch\.php\?\S+`)

// waitForURL は出力にログイン URL が出るまで待つ。
func waitForURL(t *testing.T, out *syncBuffer) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s := launchRe.FindString(out.String()); s != "" {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("ログイン URL が表示されない")
	return ""
}
