// Package token は HOPE のトークンの取得（SSO ログイン経由）と保存を扱う。
package token

import (
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// NewPassport はログイン URL に付ける使い捨ての値を作る。
func NewPassport() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// LaunchURL はブラウザで開くログイン URL を返す。
// ログインが終わると、ブラウザは moodlemobile://token=… に移動しようとする。
func LaunchURL(siteURL, passport string) string {
	q := url.Values{}
	q.Set("service", "moodle_mobile_app")
	q.Set("passport", passport)
	q.Set("urlscheme", "moodlemobile")
	return strings.TrimRight(siteURL, "/") + "/admin/tool/mobile/launch.php?" + q.Encode()
}

// Decoded は moodlemobile://token=… から取り出した結果。
type Decoded struct {
	Token string
	// SignatureOK は、このアプリが作ったログイン URL から戻ってきたものか（passport が分かるときだけ判定）。
	SignatureOK bool
	// SignatureChecked は署名を確認できたか（passport が無いときは false）。
	SignatureChecked bool
}

// ErrNoTokenParam は貼り付けた文字列に token= が無いとき。
var ErrNoTokenParam = errors.New("「token=」が見つかりません。moodlemobile://token=… の形の文字列を貼り付けてください")

// Decode は moodlemobile://token=… を含む文字列からトークンを取り出す。
// 前後に余計な文字（ブラウザのエラーメッセージなど）があってもよい。
// 中身は base64 で「署名:::トークン[:::プライベートトークン]」。プライベートトークンは使わない。
func Decode(input, siteURL, passport string) (Decoded, error) {
	i := strings.Index(input, "token=")
	if i < 0 {
		return Decoded{}, ErrNoTokenParam
	}
	enc := input[i+len("token="):]
	if j := strings.IndexAny(enc, "&\"'` \t\r\n<>"); j >= 0 {
		enc = enc[:j]
	}
	if u, err := url.QueryUnescape(enc); err == nil {
		enc = u
	}
	enc = strings.TrimSpace(enc)
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(enc, "="))
		if err != nil {
			return Decoded{}, fmt.Errorf("トークンを読み取れません（貼り付けた文字列が途中で切れていないか確認してください）")
		}
	}
	parts := strings.Split(string(raw), ":::")
	if len(parts) < 2 || parts[1] == "" {
		return Decoded{}, errors.New("トークンの形式が正しくありません")
	}
	d := Decoded{Token: parts[1]}
	if passport != "" {
		sum := md5.Sum([]byte(strings.TrimRight(siteURL, "/") + passport))
		d.SignatureChecked = true
		d.SignatureOK = parts[0] == hex.EncodeToString(sum[:])
	}
	return d, nil
}
