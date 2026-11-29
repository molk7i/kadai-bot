package notify

import (
	"context"
	"fmt"
	"io"
	"sync"
)

// DryRun は送らずに「送り先: 内容」を表示する Sender（-dry-run 用、FR-54）。
type DryRun struct {
	Dest string
	Out  io.Writer
	mu   sync.Mutex
}

// Name は送り先の名前。
func (d *DryRun) Name() string { return d.Dest }

// Send は内容を表示して、全部送れたことにする。
func (d *DryRun) Send(_ context.Context, ns []Notification) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var keys []string
	for _, n := range ns {
		fmt.Fprintf(d.Out, "[%s へ送る予定] %s（%s・緊急度 %s）\n", d.Dest, n.Title, n.Kind, n.Level)
		for _, l := range n.Lines {
			fmt.Fprintf(d.Out, "    %s\n", l)
		}
		if n.Note != "" {
			fmt.Fprintf(d.Out, "    （説明）%s\n", n.Note)
		}
		if n.URL != "" {
			fmt.Fprintf(d.Out, "    %s\n", n.URL)
		}
		keys = append(keys, n.Key)
	}
	return keys, nil
}
