// Package app はサブコマンドの中身を実装する。
package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/molk7i/kadai-bot/internal/hope"
	"github.com/molk7i/kadai-bot/internal/token"
)

// Verifier はトークンで HOPE に問い合わせて、持ち主の名前を返す。
type Verifier func(ctx context.Context, tok string) (name string, err error)

// HOPEVerifier は本物の HOPE で確認する Verifier。
func HOPEVerifier(siteURL string) Verifier {
	return func(ctx context.Context, tok string) (string, error) {
		si, err := hope.New(siteURL, hope.StaticToken(tok)).SiteInfo(ctx)
		if err != nil {
			return "", err
		}
		return si.FullName, nil
	}
}

// TokenCmd は token / token-url コマンド。
type TokenCmd struct {
	SiteURL string
	File    token.File
	Verify  Verifier
	Now     func() time.Time
	// Strict なら、このアプリが作ったログイン URL から戻ってきたもの（署名が一致するもの）しか保存しない。
	// moodlemobile:// のハンドラー経由で使う（どの Web サイトからでもハンドラーを呼べるため）。
	Strict bool
}

// passportTTL を過ぎたログイン URL の passport は、署名の確認に使わない。
const passportTTL = 24 * time.Hour

// NewLaunchURL は passport を作って保存し、ログイン URL を返す（token-url）。
func (c *TokenCmd) NewLaunchURL() (string, error) {
	p, err := token.NewPassport()
	if err != nil {
		return "", err
	}
	m, err := c.File.ReadMeta()
	if err != nil {
		return "", fmt.Errorf("%s を読めません: %w", c.File.MetaPath(), err)
	}
	m.Passport, m.PassportCreatedAt = p, c.Now()
	if err := c.File.WriteMeta(m); err != nil {
		return "", err
	}
	return token.LaunchURL(c.SiteURL, p), nil
}

// Interactive は手順を表示し、貼り付けた文字列からトークンを保存する（token）。
func (c *TokenCmd) Interactive(ctx context.Context, in io.Reader, out, errw io.Writer) error {
	u, err := c.NewLaunchURL()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, `HOPE のトークンを取得します。

1. 次の URL をパソコンのブラウザ（Chrome など）で開き、いつも通り HOPE にログインしてください。

   %s

2. ログインが終わると、白い画面のまま止まるか「アプリを開きますか？」と出ます（キャンセルで大丈夫です）。
3. F12 で開発者ツールを開き、Console に出ている「moodlemobile://token=…」を丸ごとコピーしてください。
   見当たらないときは、Network タブの「Preserve log（ログを保持）」にチェックを入れて、同じ URL をもう一度開きます。
   launch.php の Response Headers にある Location: の値をコピーしてください。

コピーした文字列を貼り付けて Enter: `, u)

	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && strings.TrimSpace(line) == "" {
		return errors.New("入力がありませんでした")
	}
	fmt.Fprintln(out)
	return c.save(ctx, line, out, errw)
}

// FromStdin は標準入力の moodlemobile://token=… を保存する（token --stdin、ハンドラー用）。
func (c *TokenCmd) FromStdin(ctx context.Context, in io.Reader, out, errw io.Writer) error {
	b, err := io.ReadAll(io.LimitReader(in, 64<<10))
	if err != nil {
		return err
	}
	return c.save(ctx, string(b), out, errw)
}

func (c *TokenCmd) save(ctx context.Context, input string, out, errw io.Writer) error {
	m, err := c.File.ReadMeta()
	if err != nil {
		return fmt.Errorf("%s を読めません: %w", c.File.MetaPath(), err)
	}
	passport := m.Passport
	if passport != "" && c.Now().Sub(m.PassportCreatedAt) > passportTTL {
		passport = "" // 古いログイン URL の passport では確認しない
	}
	d, err := token.Decode(input, c.SiteURL, passport)
	if err != nil {
		return err
	}
	if c.Strict && !(d.SignatureChecked && d.SignatureOK) {
		return errors.New("このアプリが作ったログイン URL から戻ってきたトークンではないため、保存しませんでした。通知に付いている URL か、kadai-bot token-url の URL を開いてログインし直してください")
	}
	if d.SignatureChecked && !d.SignatureOK {
		fmt.Fprintln(errw, "注意: 署名が一致しません。最後に表示したログイン URL 以外から取得した可能性があります（HOPE で確認してから保存します）。")
	}

	vctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	name, err := c.Verify(vctx, d.Token)
	if err != nil {
		if errors.Is(err, hope.ErrInvalidToken) {
			return errors.New("このトークンは HOPE で使えませんでした。もう一度ログインからやり直してください")
		}
		return fmt.Errorf("HOPE で確認できませんでした（保存していません）: %w", err)
	}

	if err := c.File.Write(d.Token); err != nil {
		return fmt.Errorf("トークンを保存できません: %w", err)
	}
	m.ObtainedAt, m.UserName = c.Now(), name
	m.Passport, m.PassportCreatedAt = "", time.Time{} // 使い終わった passport は消す
	if err := c.File.WriteMeta(m); err != nil {
		return fmt.Errorf("トークンは保存しましたが、取得日時を記録できません: %w", err)
	}
	fmt.Fprintf(out, "%s さんとして確認できました。トークンを保存しました（%s）。\n", name, c.File.Path)
	fmt.Fprintln(out, "常駐中のアプリは、次の取得のときに自動で新しいトークンに切り替わります。")
	return nil
}
