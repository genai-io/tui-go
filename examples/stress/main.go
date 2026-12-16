// Command stress preloads 50,000 transcript lines and streams tokens at high
// frequency into the tail item while displaying live render latency (µs),
// throughput, and heap stats to demonstrate tui-go's O(viewport) performance.
package main

import (
	"context"
	"fmt"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/widget"
)

const initialLines = 50000

func main() {
	doc := tui.NewList()
	for i := 0; i < initialLines; i++ {
		doc.Append(tui.Text(fmt.Sprintf(" %05d │ historical transcript message — steady cached row with zero per-frame copy", i)))
	}
	live := tui.Text(" LIVE  │ warming up…")
	doc.Append(live)

	view := tui.Scroll(doc, tui.FollowEnd, tui.PrimaryScroll)

	var (
		paused    atomic.Bool
		tokens    atomic.Int64
		lastUS    atomic.Int64
		avgUS     atomic.Int64
		heapMB    atomic.Uint64
		totalRows atomic.Int64
	)
	totalRows.Store(initialLines + 1)

	header := widget.NewStatusBar()
	refreshHeader := func() {
		state := "STREAMING"
		if paused.Load() {
			state = "PAUSED"
		}
		rows := totalRows.Load()
		tok := tokens.Load()
		cur := lastUS.Load()
		avg := avgUS.Load()
		mb := float64(heapMB.Load()) / (1024 * 1024)

		header.SetLeft(func(th *tui.Theme) string {
			badgeColor := th.Success
			if state == "PAUSED" {
				badgeColor = th.Warning
			}
			return " " + th.Style().Fg(badgeColor).Bold().Render("● "+state) +
				th.Fg(th.TextBright, fmt.Sprintf("  %d lines", rows)) +
				th.Fg(th.Muted, fmt.Sprintf("  %d tokens", tok))
		})
		header.SetSegments(
			widget.StatusSegment{Priority: 1, Text: func(th *tui.Theme) string {
				return th.Style().Fg(th.Accent).Bold().Render(fmt.Sprintf("update %d µs (avg %d µs)", cur, avg))
			}},
			widget.StatusSegment{Priority: 2, Text: func(th *tui.Theme) string {
				return th.Fg(th.Muted, fmt.Sprintf("heap %.1f MB", mb))
			}},
			widget.StatusSegment{Priority: 3, Text: func(th *tui.Theme) string {
				return th.Fg(th.Dim, "Space pause · b +10k · g/G top/end · q quit")
			}},
		)
	}
	refreshHeader()

	app := tui.New(tui.Options{
		MinFrameInterval: 8 * time.Millisecond, // up to 120fps
	})
	app.SetRoot(tui.VStack(
		header,
		tui.Fixed(1, tui.Rule()),
		tui.Expand(view),
	))

	app.Bind("ctrl+c", app.Quit)
	app.Bind("q", app.Quit)
	app.Bind(" ", func() {
		paused.Store(!paused.Load())
		refreshHeader()
	})
	app.Bind("g", func() { view.ScrollToStart() })
	app.Bind("G", func() { view.ScrollToEnd() })
	app.Bind("b", func() {
		base := doc.Len()
		for i := 0; i < 10000; i++ {
			doc.Append(tui.Text(fmt.Sprintf(" %05d │ burst appended transcript row", base+i)))
		}
		live = tui.Text(" LIVE  │ burst complete, streaming…")
		doc.Append(live)
		totalRows.Store(int64(doc.Len()))
		view.ScrollToEnd()
		refreshHeader()
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		ticker := time.NewTicker(time.Millisecond) // ~1,000 token updates/sec
		defer ticker.Stop()
		var ms runtime.MemStats
		var sumUS int64
		var samples int64
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if paused.Load() {
					continue
				}
				n := tokens.Add(1)
				app.Update(func() {
					start := time.Now()
					live.Set(fmt.Sprintf(" LIVE  │ token #%06d  [O(viewport) tail update · total %d lines]", n, totalRows.Load()))
					dt := time.Since(start).Microseconds()
					lastUS.Store(dt)
					sumUS += dt
					samples++
					avgUS.Store(sumUS / samples)
					if n%120 == 0 {
						runtime.ReadMemStats(&ms)
						heapMB.Store(ms.HeapAlloc)
					}
					refreshHeader()
				})
			}
		}
	}()

	_ = app.Run(ctx)
}
