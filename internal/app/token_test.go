package app

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/token"
)

const site = "https://hope.fun.ac.jp"

func returned(passport, tok string) string {
	sum := md5.Sum([]byte(site + passport))
	return "moodlemobile://token=" + base64.StdEncoding.EncodeToString([]byte(hex.EncodeToString(sum[:])+":::"+tok))
}

func newCmd(t *testing.T, verify Verifier) (*TokenCmd, *time.Time) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	return &TokenCmd{
		SiteURL: site,
		File:    token.File{Path: filepath.Join(t.TempDir(), "secrets", "hope_token")},
		Verify:  verify,
		Now:     func() time.Time { return now },
	}, &now
}

func okVerifier(want string) Verifier {
	return func(_ context.Context, tok string) (string, error) {
		if tok != want {
			return "", fmt.Errorf("想定外のトークン %q: %w", tok, hope.ErrInvalidToken)
		}
		return "未来 太郎", nil
	}
}

func passportOf(t *testing.T, launch string) string {
	u, err := url.Parse(launch)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("passport")
}

func TestInteractive(t *testing.T) {
	c, _ := newCmd(t, okVerifier("NEW"))
	// Interactive が表示する URL の passport を使って「ブラウザから戻ってきた文字列」を作る
	pr, pw := ioPipe()
	var out, errw syncBuffer
	done := make(chan error)
	go func() { done <- c.Interactive(context.Background(), pr, &out, &errw) }()
	launch := waitForURL(t, &out)
	fmt.Fprintln(pw, returned(passportOf(t, launch), "NEW"))
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if tok, _ := c.File.Read(); tok != "NEW" {
		t.Errorf("保存されたトークン = %q", tok)
	}
	m, _ := c.File.ReadMeta()
	if m.UserName != "未来 太郎" || m.ObtainedAt.IsZero() || m.Passport != "" {
		t.Errorf("Meta = %+v", m)
	}
	if !strings.Contains(out.String(), "未来 太郎 さんとして確認できました") || errw.Len() != 0 {
		t.Errorf("out=%s err=%s", out.String(), errw.String())
	}
	if strings.Contains(out.String()+errw.String(), "NEW\n") {
		t.Error("トークンを画面に出さない")
	}
}

func TestFromStdinUsesSavedPassport(t *testing.T) {
	c, _ := newCmd(t, okVerifier("T2"))
	launch, err := c.NewLaunchURL() // token-url
	if err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	err = c.FromStdin(context.Background(), strings.NewReader(returned(passportOf(t, launch), "T2")), &out, &errw)
	if err != nil {
		t.Fatal(err)
	}
	if errw.Len() != 0 {
		t.Errorf("署名は一致するはず: %s", errw.String())
	}
	if tok, _ := c.File.Read(); tok != "T2" {
		t.Errorf("tok = %q", tok)
	}
}

func TestSignatureMismatchWarnsButSaves(t *testing.T) {
	c, _ := newCmd(t, okVerifier("T3"))
	c.NewLaunchURL()
	var out, errw bytes.Buffer
	if err := c.FromStdin(context.Background(), strings.NewReader(returned("someone-else", "T3")), &out, &errw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errw.String(), "署名が一致しません") {
		t.Errorf("警告が出るはず: %q", errw.String())
	}
}

func TestOldPassportIsNotChecked(t *testing.T) {
	c, now := newCmd(t, okVerifier("T4"))
	c.NewLaunchURL()
	*now = now.Add(passportTTL + time.Hour)
	var out, errw bytes.Buffer
	if err := c.FromStdin(context.Background(), strings.NewReader(returned("someone-else", "T4")), &out, &errw); err != nil {
		t.Fatal(err)
	}
	if errw.Len() != 0 {
		t.Errorf("古い passport では確認しない: %q", errw.String())
	}
}

func TestInvalidTokenIsNotSaved(t *testing.T) {
	c, _ := newCmd(t, okVerifier("GOOD"))
	c.File.Write("OLD")
	var out, errw bytes.Buffer
	err := c.FromStdin(context.Background(), strings.NewReader(returned("", "BAD")), &out, &errw)
	if err == nil || !strings.Contains(err.Error(), "使えませんでした") {
		t.Fatalf("err = %v", err)
	}
	if tok, _ := c.File.Read(); tok != "OLD" {
		t.Error("使えないトークンで上書きしない")
	}
}

func TestVerifyNetworkErrorIsNotSaved(t *testing.T) {
	c, _ := newCmd(t, func(context.Context, string) (string, error) { return "", errors.New("connection refused") })
	var out, errw bytes.Buffer
	err := c.FromStdin(context.Background(), strings.NewReader(returned("", "X")), &out, &errw)
	if err == nil || !strings.Contains(err.Error(), "保存していません") {
		t.Fatalf("err = %v", err)
	}
	if tok, _ := c.File.Read(); tok != "" {
		t.Error("確認できなければ保存しない")
	}
}

func TestEmptyInput(t *testing.T) {
	c, _ := newCmd(t, okVerifier("X"))
	var out, errw bytes.Buffer
	if err := c.Interactive(context.Background(), strings.NewReader(""), &out, &errw); err == nil {
		t.Error("入力が無ければエラー")
	}
	if err := c.FromStdin(context.Background(), strings.NewReader("hello"), &out, &errw); !errors.Is(err, token.ErrNoTokenParam) {
		t.Errorf("token= が無い: %v", err)
	}
}

func TestStrictRequiresOurSignature(t *testing.T) {
	c, _ := newCmd(t, okVerifier("T5"))
	c.Strict = true
	var out, errw bytes.Buffer
	// passport が無い（ログイン URL を作っていない）
	if err := c.FromStdin(context.Background(), strings.NewReader(returned("x", "T5")), &out, &errw); err == nil {
		t.Error("署名を確認できなければ保存しない")
	}
	launch, _ := c.NewLaunchURL()
	// 別の passport（他のサイトが作ったもの）
	if err := c.FromStdin(context.Background(), strings.NewReader(returned("someone-else", "T5")), &out, &errw); err == nil {
		t.Error("署名が合わなければ保存しない")
	}
	if tok, _ := c.File.Read(); tok != "" {
		t.Error("保存されていない")
	}
	// このアプリの passport
	if err := c.FromStdin(context.Background(), strings.NewReader(returned(passportOf(t, launch), "T5")), &out, &errw); err != nil {
		t.Fatal(err)
	}
	if tok, _ := c.File.Read(); tok != "T5" {
		t.Error("保存される")
	}
}
