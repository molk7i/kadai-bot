package htmltext

import (
	"reflect"
	"strings"
	"testing"
)

func TestPlain(t *testing.T) {
	in := `<p>レポート課題4について</p><p>以下を&nbsp;提出&amp;確認すること。<br>形式：PDF</p>
<ul><li>A4 で 2 枚</li><li>12/4 23:59 まで</li></ul><script>alert(1)</script><p></p><p></p><p>以上</p>`
	want := "レポート課題4について\n以下を 提出&確認すること。\n形式：PDF\n\n・A4 で 2 枚\n・12/4 23:59 まで\n\n以上"
	if got := Plain(in); got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

func TestExcerpt(t *testing.T) {
	if got := Excerpt("一行目\n二行目", 100); got != "一行目 二行目" {
		t.Errorf("改行は空白に: %q", got)
	}
	if got := Excerpt(strings.Repeat("あ", 10), 5); got != "ああああ…" {
		t.Errorf("切り詰め: %q", got)
	}
}

func TestSplit(t *testing.T) {
	s := strings.Repeat("a", 6) + "\n" + strings.Repeat("b", 6)
	if got := Split(s, 10); !reflect.DeepEqual(got, []string{"aaaaaa", "bbbbbb"}) {
		t.Errorf("改行で区切る: %q", got)
	}
	if got := Split(strings.Repeat("c", 25), 10); len(got) != 3 || len(got[0]) != 10 {
		t.Errorf("改行が無ければ文字数で: %q", got)
	}
	if Split("", 10) != nil {
		t.Error("空なら nil")
	}
}
