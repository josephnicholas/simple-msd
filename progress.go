package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/mattn/go-isatty"
	"github.com/vbauerster/mpb"
	"github.com/vbauerster/mpb/decor"

	"simple-msd/core"
)

type terminalProgress struct {
	mu       sync.Mutex
	renderer *mpb.Progress
	cancel   context.CancelFunc
	bars     map[int64]*mpb.Bar
	single   bool
	total    int64
}

func newProgress(out io.Writer, total int64, single bool) *terminalProgress {
	f, ok := out.(*os.File)
	if !ok || !isatty.IsTerminal(f.Fd()) || os.Getenv("TERM") == "dumb" || total == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &terminalProgress{
		renderer: mpb.New(mpb.WithContext(ctx), mpb.WithOutput(out)),
		cancel:   cancel,
		bars:     make(map[int64]*mpb.Bar),
		single:   single,
		total:    total,
	}
}

func (p *terminalProgress) update(update core.Progress) {
	p.mu.Lock()
	defer p.mu.Unlock()

	id := update.Chunk
	if p.single {
		id = 0
	}
	bar := p.bars[id]
	if bar == nil {
		size := update.Size
		label := fmt.Sprintf("%d/%d %s ", update.Chunk, update.Chunks, update.Host)
		if p.single {
			size, label = p.total, "Total "
		}
		bar = p.renderer.AddBar(size,
			mpb.BarPriority(int(id)),
			mpb.PrependDecorators(decor.Name(label), decor.CountersKibiByte("%.1f / %.1f ")),
			mpb.AppendDecorators(decor.Percentage(decor.WC{W: 5}), decor.AverageSpeed(decor.UnitKiB, "  %.1f")),
		)
		p.bars[id] = bar
	}
	bar.IncrBy(int(update.Delta))
}

func (p *terminalProgress) finish(failed bool) {
	defer p.cancel()
	if failed {
		p.cancel()
	}
	p.renderer.Wait()
}
