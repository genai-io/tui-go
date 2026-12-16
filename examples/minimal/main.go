// Command minimal demonstrates tui-go's first-principles API in ~40 lines:
// two imports (tui + widget), zero boilerplate, streaming Markdown, and
// native fullscreen ergonomics (scroll, copy, Ctrl+F search, ExitDumpTranscript).
package main

import (
	"context"
	"strings"
	"time"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/widget"
)

func main() {
	doc := tui.NewList(
		tui.Text("Welcome to tui-go — type a message and press Enter (Ctrl+F search · Ctrl+C quit)").Pad(1, 0),
		tui.Spacer(1),
	)
	view := tui.Scroll(doc, tui.FollowEnd)
	app := tui.New(tui.Options{ExitOutput: tui.ExitDumpTranscript})

	var ed *widget.Editor
	ed = widget.NewEditor(widget.EditorOptions{
		Prompt:      "❯ ",
		Placeholder: "Ask anything…",
		OnSubmit: func(text string) {
			prompt := strings.TrimSpace(text)
			if prompt == "" {
				return
			}
			ed.AddHistory(prompt)
			ed.SetText("")
			doc.Append(tui.Text("❯ "+prompt).Pad(1, 0), tui.Spacer(1))

			reply := widget.NewMarkdown(widget.MarkdownOptions{PadX: 1})
			doc.Append(reply, tui.Spacer(1))
			view.ScrollToEnd()

			go func() {
				chunks := []string{
					"Received **", prompt, "**.\n\n",
					"- **Zero cell buffer**: line-level diff + `DEC 2026`\n",
					"- **O(viewport) streaming**: 50,000+ lines at ~13 µs/frame\n",
					"- **Two imports**: `tui` + `tui/widget`\n",
				}
				for _, chunk := range chunks {
					time.Sleep(80 * time.Millisecond)
					app.Update(func() { reply.Append(chunk) })
				}
			}()
		},
	})

	app.SetRoot(tui.VStack(
		tui.Expand(view),
		tui.Fixed(1, tui.Rule()),
		tui.Clamp(1, 6, ed),
		tui.Fixed(1, tui.Rule()),
	))
	app.SetFocus(ed)
	app.Bind("ctrl+c", app.Quit)
	app.Bind("ctrl+f", app.StartSearch)
	_ = app.Run(context.Background())
}
