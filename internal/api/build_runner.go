package api

import (
	"context"
	"fmt"
	"sync"
	"time"

	"cbeta-zen/internal/db"
)

// BuildManager runs database builds in a background goroutine with live log buffer.
type BuildManager struct {
	mu       sync.Mutex
	running  bool
	started  time.Time
	finished time.Time
	lines    []string
	errMsg   string
	outPath  string
	cancel   context.CancelFunc
}

func NewBuildManager() *BuildManager { return &BuildManager{} }

func (b *BuildManager) Start(opts db.BuildOptions) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.running {
		return fmt.Errorf("已有数据库构建任务正在运行")
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.running = true
	b.started = time.Now()
	b.finished = time.Time{}
	b.lines = nil
	b.errMsg = ""
	b.outPath = opts.OutPath
	b.cancel = cancel

	go func() {
		opts.Logf = func(format string, args ...any) {
			line := time.Now().Format("15:04:05 ") + fmt.Sprintf(format, args...)
			b.mu.Lock()
			b.lines = append(b.lines, line)
			if len(b.lines) > 600 {
				b.lines = append([]string(nil), b.lines[len(b.lines)-600:]...)
			}
			b.mu.Unlock()
		}
		err := db.Build(ctx, opts)
		b.mu.Lock()
		b.running = false
		b.finished = time.Now()
		if err != nil {
			b.errMsg = err.Error()
		}
		b.mu.Unlock()
	}()
	return nil
}

func (b *BuildManager) Cancel() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancel != nil {
		b.cancel()
	}
}

func (b *BuildManager) Status() map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	lines := make([]string, len(b.lines))
	copy(lines, b.lines)
	return map[string]any{
		"running":     b.running,
		"started_at":  b.started,
		"finished_at": b.finished,
		"lines":       lines,
		"error":       b.errMsg,
		"out_path":    b.outPath,
	}
}
