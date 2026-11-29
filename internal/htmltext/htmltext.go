// Package htmltext は HOPE の説明文（HTML）を、読みやすい普通の文章にする。
package htmltext

import (
	"html"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	reBreak   = regexp.MustCompile(`(?i)<br\s*/?>|</(p|div|ul|ol|tr|h[1-6]|blockquote|pre)>`)
	reItem    = regexp.MustCompile(`(?i)<li[^>]*>`)
	reDrop    = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	reTag     = regexp.MustCompile(`(?s)<[^>]*>`)
	reSpaces  = regexp.MustCompile(`[ \t\x{3000}\x{00a0}]+`)
	reNewline = regexp.MustCompile(`\n{3,}`)
)

// Plain は HTML を文章にする。段落・改行・箇条書きは改行として残す。
func Plain(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = reDrop.ReplaceAllString(s, "")
	s = reItem.ReplaceAllString(s, "\n・")
	s = reBreak.ReplaceAllString(s, "\n")
	s = reTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(reSpaces.ReplaceAllString(l, " "))
	}
	s = strings.Join(lines, "\n")
	return strings.TrimSpace(reNewline.ReplaceAllString(s, "\n\n"))
}

// Excerpt は先頭 max 文字（改行は空白にまとめる）。切ったら末尾に「…」。
func Excerpt(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max-1]) + "…"
}

// Split は max 文字以内の塊に分ける（なるべく改行で区切る）。
func Split(s string, max int) []string {
	var out []string
	r := []rune(s)
	for len(r) > max {
		cut := max
		for i := max - 1; i > max/2; i-- {
			if r[i] == '\n' {
				cut = i + 1
				break
			}
		}
		out = append(out, strings.TrimRight(string(r[:cut]), "\n"))
		r = r[cut:]
	}
	if len(r) > 0 {
		out = append(out, string(r))
	}
	return out
}
