package config

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// LoadDotEnv は KEY=VALUE 形式のファイルを読み、まだ設定されていない環境変数だけを設定する。
// ファイルが無ければ何もしない（Docker では env_file で渡すため）。
func LoadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		n++
		k, v, ok, err := parseDotEnvLine(sc.Text())
		if err != nil {
			return fmt.Errorf("%s の %d 行目: %w", path, n, err)
		}
		if !ok {
			continue
		}
		if _, exists := os.LookupEnv(k); !exists {
			if err := os.Setenv(k, v); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

// parseDotEnvLine は 1 行を解釈する。空行・コメントなら ok=false。
func parseDotEnvLine(line string) (key, value string, ok bool, err error) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false, nil
	}
	line = strings.TrimPrefix(line, "export ")
	k, v, found := strings.Cut(line, "=")
	if !found {
		return "", "", false, fmt.Errorf("「=」がありません")
	}
	k = strings.TrimSpace(k)
	if k == "" {
		return "", "", false, fmt.Errorf("名前が空です")
	}
	v = strings.TrimSpace(v)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		v = v[1 : len(v)-1]
	} else if i := strings.Index(v, " #"); i >= 0 {
		v = strings.TrimSpace(v[:i]) // 行末コメント（引用符の外だけ）
	}
	return k, v, true, nil
}
