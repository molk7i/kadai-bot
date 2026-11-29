package token

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const site = "https://hope.fun.ac.jp"

func launchReturn(siteURL, passport, tok string) string {
	sum := md5.Sum([]byte(siteURL + passport))
	raw := hex.EncodeToString(sum[:]) + ":::" + tok + ":::private-should-be-ignored"
	return "moodlemobile://token=" + base64.StdEncoding.EncodeToString([]byte(raw))
}

func TestLaunchURL(t *testing.T) {
	u, err := url.Parse(LaunchURL(site+"/", "abc"))
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "hope.fun.ac.jp" || u.Path != "/admin/tool/mobile/launch.php" {
		t.Errorf("URL = %s", u)
	}
	q := u.Query()
	if q.Get("service") != "moodle_mobile_app" || q.Get("passport") != "abc" || q.Get("urlscheme") != "moodlemobile" {
		t.Errorf("query = %v", q)
	}
}

func TestNewPassport(t *testing.T) {
	a, _ := NewPassport()
	b, _ := NewPassport()
	if len(a) != 32 || a == b {
		t.Errorf("passport = %q, %q", a, b)
	}
}

func TestDecode(t *testing.T) {
	good := launchReturn(site, "pp", "TOKEN123")
	tests := []struct {
		name, input, passport string
		wantTok               string
		wantChecked, wantOK   bool
		wantErr               bool
	}{
		{name: "そのまま", input: good, passport: "pp", wantTok: "TOKEN123", wantChecked: true, wantOK: true},
		{name: "コンソールのエラー文ごと",
			input:    `Failed to launch '` + good + `' because the scheme does not have a registered handler.`,
			passport: "pp", wantTok: "TOKEN123", wantChecked: true, wantOK: true},
		{name: "Location ヘッダーの行", input: "location: " + good + "\r\n", passport: "pp", wantTok: "TOKEN123", wantChecked: true, wantOK: true},
		{name: "URL エンコード", input: "moodlemobile://token=" + url.QueryEscape(strings.TrimPrefix(good, "moodlemobile://token=")), passport: "pp", wantTok: "TOKEN123", wantChecked: true, wantOK: true},
		{name: "Windows が末尾に / を付け足した", input: good + "/", passport: "pp", wantTok: "TOKEN123", wantChecked: true, wantOK: true},
		{name: "末尾の / ＋改行", input: good + "/\r\n", passport: "pp", wantTok: "TOKEN123", wantChecked: true, wantOK: true},
		{name: "別の passport", input: good, passport: "other", wantTok: "TOKEN123", wantChecked: true, wantOK: false},
		{name: "passport 不明", input: good, passport: "", wantTok: "TOKEN123"},
		{name: "token= が無い", input: "moodlemobile://", wantErr: true},
		{name: "base64 でない", input: "moodlemobile://token=!!!", wantErr: true},
		{name: "形式が違う", input: "moodlemobile://token=" + base64.StdEncoding.EncodeToString([]byte("nocolon")), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := Decode(tt.input, site, tt.passport)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("エラーになるはず: %+v", d)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if d.Token != tt.wantTok || d.SignatureChecked != tt.wantChecked || d.SignatureOK != tt.wantOK {
				t.Errorf("got %+v", d)
			}
		})
	}
}

func TestFile(t *testing.T) {
	dir := t.TempDir()
	f := File{Path: filepath.Join(dir, "secrets", "hope_token")}

	if tok, err := f.Read(); err != nil || tok != "" {
		t.Errorf("無いときは空: %q %v", tok, err)
	}
	p := f.Provider("from-env")
	if tok, _ := p(); tok != "from-env" {
		t.Errorf("ファイルが無ければ .env の値: %q", tok)
	}

	if err := f.Write("tok-1"); err != nil {
		t.Fatal(err)
	}
	if tok, _ := p(); tok != "tok-1" {
		t.Errorf("ファイルを優先: %q", tok)
	}
	f.Write("tok-2")
	if tok, _ := p(); tok != "tok-2" {
		t.Errorf("書き換えたら次の呼び出しで切り替わる: %q", tok)
	}

	for _, path := range []string{f.Path, filepath.Dir(f.Path)} {
		info, _ := os.Stat(path)
		want := os.FileMode(0o600)
		if info.IsDir() {
			want = 0o700
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s のパーミッション = %v", path, info.Mode().Perm())
		}
	}

	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	if err := f.WriteMeta(Meta{ObtainedAt: now, UserName: "未来 太郎"}); err != nil {
		t.Fatal(err)
	}
	m, err := f.ReadMeta()
	if err != nil || !m.ObtainedAt.Equal(now) || m.UserName != "未来 太郎" {
		t.Errorf("Meta = %+v, %v", m, err)
	}
	if m, _ := (File{Path: filepath.Join(dir, "none")}).ReadMeta(); !m.ObtainedAt.IsZero() {
		t.Error("無いときは空の Meta")
	}
}

func TestDecodeTrailingSlashAllLengths(t *testing.T) {
	// パディング（=）の数が 0・1・2 のどれでも、付け足された / を取り除いて読めること
	for _, tok := range []string{"A", "AB", "ABC", "ABCD", "token-with-length-17", "end?"} { // "end?" は base64 の最後が「/」になる
		in := launchReturn(site, "pp", tok) + "/"
		d, err := Decode(in, site, "pp")
		if err != nil || d.Token != tok || !d.SignatureOK {
			t.Errorf("%q: %+v %v", tok, d, err)
		}
	}
}
