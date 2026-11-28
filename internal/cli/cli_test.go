package cli

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantName string
		wantArgs []string
		wantEnv  string
		wantDry  bool
		wantErr  bool
	}{
		{name: "引数なしは run", args: nil, wantName: "run", wantEnv: ".env"},
		{name: "サブコマンドと引数", args: []string{"test", "line"}, wantName: "test", wantArgs: []string{"line"}, wantEnv: ".env"},
		{name: "オプション", args: []string{"-env", "x.env", "-dry-run", "once"}, wantName: "once", wantEnv: "x.env", wantDry: true},
		{name: "version", args: []string{"version"}, wantName: "version", wantEnv: ".env"},
		{name: "不明なコマンド", args: []string{"hello"}, wantErr: true},
		{name: "不明なオプション", args: []string{"-x"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.args, io.Discard)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("エラーになるはずが %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Name != tt.wantName || got.Opts.EnvPath != tt.wantEnv || got.Opts.DryRun != tt.wantDry {
				t.Errorf("got %+v", got)
			}
			if strings.Join(got.Args, ",") != strings.Join(tt.wantArgs, ",") {
				t.Errorf("args = %v, want %v", got.Args, tt.wantArgs)
			}
		})
	}
}

func TestRun(t *testing.T) {
	called := ""
	handlers := map[string]Handler{
		"preview": func(c Command, out, _ io.Writer) error { called = c.Name; io.WriteString(out, "ok"); return nil },
		"once":    func(Command, io.Writer, io.Writer) error { return errors.New("失敗") },
	}
	tests := []struct {
		args     []string
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{args: []string{"preview"}, wantCode: ExitOK, wantOut: "ok"},
		{args: []string{"once"}, wantCode: ExitError, wantErr: "失敗"},
		{args: []string{"token"}, wantCode: ExitNotImplYet, wantErr: "#5"},
		{args: []string{"version"}, wantCode: ExitOK, wantOut: "kadai-bot dev"},
		{args: []string{"-h"}, wantCode: ExitOK, wantErr: "使い方"},
		{args: []string{"nope"}, wantCode: ExitUsage, wantErr: "不明なコマンド"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var out, errb bytes.Buffer
			code := Run(tt.args, handlers, &out, &errb)
			if code != tt.wantCode {
				t.Errorf("code = %d, want %d (stderr: %s)", code, tt.wantCode, errb.String())
			}
			if !strings.Contains(out.String(), tt.wantOut) {
				t.Errorf("stdout = %q, want contains %q", out.String(), tt.wantOut)
			}
			if !strings.Contains(errb.String(), tt.wantErr) {
				t.Errorf("stderr = %q, want contains %q", errb.String(), tt.wantErr)
			}
		})
	}
	if called != "preview" {
		t.Errorf("preview ハンドラーが呼ばれていない")
	}
}
