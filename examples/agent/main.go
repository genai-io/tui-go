// Command agent is a complete AI Agent CLI prototype demonstrating tui-go's
// full feature set in ~160 lines:
//   - Streaming Markdown + collapsible tool-call cards (historical mutation!)
//   - Docked tui.Slot approval bar (transcript stays visible & scrollable)
//   - Command Palette overlay (Ctrl+P) with fuzzy search & IME cursor
//   - Runtime Fullscreen <-> Inline toggle (Ctrl+T) & Dark <-> Light switch (Ctrl+D)
//   - In-page search (Ctrl+F), selection + OSC 52 copy, OSC 133 prompt jumps
package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/widget"
)

// toolCard is a custom stateful component embedding tui.Node.
// Mutating expanded and calling Changed() updates only this slot in O(1).
type toolCard struct {
	tui.Node
	name     string
	command  string
	output   string
	status   string
	expanded bool
}

func (c *toolCard) Toggle() {
	c.expanded = !c.expanded
	c.Changed()
}

func (c *toolCard) SetResult(status, output string) {
	c.status = status
	c.output = output
	c.Changed()
}

func (c *toolCard) Render(ctx tui.RenderContext, width int) []string {
	return c.Cache(ctx, width, func(w int) []string {
		th := ctx.ThemeOrDefault()
		dot := th.Fg(th.Success, "●")
		if c.status == "running" {
			dot = th.Fg(th.Warning, "●")
		} else if c.status == "denied" {
			dot = th.Fg(th.Error, "●")
		}
		caret := "▸"
		if c.expanded {
			caret = "▾"
		}
		header := fmt.Sprintf(" %s %s %s %s", dot, th.Style().Fg(th.TextBright).Bold().Render(c.name), th.Fg(th.Muted, c.command), th.Fg(th.Dim, caret))
		rows := []string{ansi.Truncate(header, w, "…")}
		if c.expanded && c.output != "" {
			for _, line := range strings.Split(strings.TrimRight(c.output, "\n"), "\n") {
				rows = append(rows, ansi.Truncate("   "+th.Fg(th.Dim, "│ ")+th.Fg(th.Muted, line), w, "…"))
			}
		}
		return rows
	})
}

// approvalBar is a lightweight docked prompt mounted inside inputSlot.
type approvalBar struct {
	tui.Node
	command  string
	onDecide func(approved bool)
}

func (a *approvalBar) HandleKey(k tui.KeyEvent) bool {
	if k.Code == tui.KeyRune {
		switch k.Rune {
		case 'y', 'Y':
			a.onDecide(true)
			return true
		case 'n', 'N':
			a.onDecide(false)
			return true
		}
	}
	if k.Code == tui.KeyEscape {
		a.onDecide(false)
		return true
	}
	return false
}

func (a *approvalBar) Render(ctx tui.RenderContext, width int) []string {
	return a.Cache(ctx, width, func(w int) []string {
		th := ctx.ThemeOrDefault()
		l1 := " " + th.Style().Fg(th.Warning).Bold().Render("Approve shell command?") + "  " + th.Fg(th.TextBright, a.command)
		l2 := " " + th.Fg(th.Success, "[y] Approve") + "   " + th.Fg(th.Error, "[n] Deny") + "   " + th.Fg(th.Dim, "(transcript above stays scrollable)")
		return []string{ansi.Truncate(l1, w, "…"), ansi.Truncate(l2, w, "…")}
	})
}

func main() {
	doc := tui.NewList(
		tui.ThemedText(func(th *tui.Theme) string {
			return th.Style().Fg(th.Accent).Bold().Render("tui-go agent") +
				th.Fg(th.Muted, "  ·  Ctrl+P palette · Ctrl+O toggle tools · Ctrl+F search · Ctrl+T mode · Ctrl+D theme")
		}).Pad(1, 0),
		tui.Spacer(1),
	)
	view := tui.Scroll(doc, tui.FollowEnd, tui.PrimaryScroll)
	app := tui.New(tui.Options{ExitOutput: tui.ExitDumpTranscript})

	var tools []*toolCard
	spinner := widget.NewSpinner("")
	busy := false

	status := widget.NewStatusBar()
	refreshStatus := func() {
		mode := "fullscreen"
		if app.Mode() == tui.ModeInline {
			mode = "inline"
		}
		status.SetLeft(func(th *tui.Theme) string {
			return " " + th.Style().Fg(th.Success).Bold().Render("● "+mode) + th.Fg(th.Dim, "  "+app.Theme().Name)
		})
		status.SetSegments(
			widget.StatusSegment{Priority: 1, Text: func(th *tui.Theme) string { return th.Fg(th.Muted, "Ctrl+P palette") }},
			widget.StatusSegment{Priority: 2, Text: func(th *tui.Theme) string { return th.Fg(th.Dim, "Ctrl+O tools") }},
			widget.StatusSegment{Priority: 3, Text: func(th *tui.Theme) string { return th.Fg(th.Dim, "Ctrl+T mode") }},
			widget.StatusSegment{Priority: 4, Text: func(th *tui.Theme) string { return th.Fg(th.Dim, "Ctrl+D theme") }},
		)
	}
	refreshStatus()

	var ed *widget.Editor
	var inputSlot *tui.Slot

	streamReply := func(md *widget.Markdown, text string) {
		go func() {
			for _, word := range strings.Split(text, " ") {
				time.Sleep(25 * time.Millisecond)
				app.Update(func() {
					spinner.Tick()
					md.Append(word + " ")
				})
			}
			app.Update(func() { busy = false })
		}()
	}

	ed = widget.NewEditor(widget.EditorOptions{
		Prompt:      "❯ ",
		Placeholder: "Try 'run tests' for an inline approval flow, or ask any question…",
		OnSubmit: func(text string) {
			prompt := strings.TrimSpace(text)
			if prompt == "" {
				return
			}
			ed.AddHistory(prompt)
			ed.SetText("")
			doc.Append(
				tui.ThemedText(func(th *tui.Theme) string {
					return ansi.PromptStartMarker + th.Style().Fg(th.Focus).Bold().Render("❯ ") + th.Fg(th.TextBright, prompt)
				}).Pad(1, 0),
				tui.Spacer(1),
			)

			// Demonstrate docked Slot approval + collapsible tool card.
			if strings.Contains(strings.ToLower(prompt), "test") || strings.Contains(strings.ToLower(prompt), "run") {
				card := &toolCard{name: "bash", command: "go test -race ./...", status: "running", expanded: true}
				tools = append(tools, card)
				doc.Append(card, tui.Spacer(1))
				view.ScrollToEnd()

				inputSlot.Set(&approvalBar{
					command: card.command,
					onDecide: func(approved bool) {
						inputSlot.Set(ed)
						reply := widget.NewMarkdown(widget.MarkdownOptions{PadX: 1})
						doc.Append(reply, tui.Spacer(1))
						if !approved {
							card.SetResult("denied", "command rejected by user")
							reply.SetText("Skipped running `go test -race ./...`.")
							return
						}
						card.SetResult("done", "ok  github.com/genai-io/tui-go        0.41s\nok  github.com/genai-io/tui-go/widget 0.28s")
						busy = true
						spinner.SetLabel("Summarizing results…")
						streamReply(reply, "All packages passed with `-race` enabled! Press **Ctrl+O** anytime to collapse or expand the tool output above.")
					},
				})
				return
			}

			reply := widget.NewMarkdown(widget.MarkdownOptions{PadX: 1})
			doc.Append(reply, tui.Spacer(1))
			view.ScrollToEnd()
			busy = true
			spinner.SetLabel("Streaming reply…")
			streamReply(reply, fmt.Sprintf(
				"Answered **%s**.\n\n| Capability | Status |\n| --- | --- |\n| O(viewport) List | Active |\n| [tui-go](https://github.com/genai-io/tui-go) | Ready |",
				prompt,
			))
		},
	})
	inputSlot = tui.NewSlot(ed)

	openPalette := func() {
		var h *tui.OverlayHandle
		sel := widget.NewSelect(widget.SelectOptions{
			Searchable: true,
			Items: []widget.SelectItem{
				{Label: "Toggle Theme", Value: "theme", Description: "Dark / Light"},
				{Label: "Toggle Screen Mode", Value: "mode", Description: "Fullscreen / Inline"},
				{Label: "Toggle Tool Cards", Value: "tools", Description: "Expand / Collapse history"},
				{Label: "Clear Transcript", Value: "clear", Description: "Reset conversation"},
				{Label: "Quit", Value: "quit", Description: "Exit cleanly"},
			},
			OnSelect: func(it widget.SelectItem) {
				h.Hide()
				switch it.Value {
				case "theme":
					if app.Theme().Name == "dark" {
						app.SetTheme(tui.DefaultLight())
					} else {
						app.SetTheme(tui.DefaultDark())
					}
					refreshStatus()
				case "mode":
					if app.Mode() == tui.ModeFullscreen {
						app.SetMode(tui.ModeInline)
					} else {
						app.SetMode(tui.ModeFullscreen)
					}
					refreshStatus()
				case "tools":
					for _, c := range tools {
						c.Toggle()
					}
				case "clear":
					doc.Clear()
					tools = nil
				case "quit":
					app.Quit()
				}
			},
			OnCancel: func() { h.Hide() },
		})
		h = app.ShowOverlay(
			tui.Box(sel, tui.BoxOptions{Title: "Command Palette", Border: tui.BorderRounded, PadX: 1}),
			tui.OverlayOptions{Anchor: tui.AnchorCenter, Width: tui.Percent(60), MinWidth: 34, MaxWidth: 68, BackdropDim: true, OnBackdropClick: func() { h.Hide() }},
		)
	}

	app.SetRoot(tui.VStack(
		tui.Expand(view),
		tui.When(func() bool { return busy }, tui.HStack(tui.Spacer(0), spinner)),
		tui.Fixed(1, tui.Rule()),
		tui.Clamp(1, 8, inputSlot),
		tui.Fixed(1, tui.Rule()),
		status,
	))
	app.SetFocus(inputSlot)

	app.Bind("ctrl+c", app.Quit)
	app.Bind("ctrl+p", openPalette)
	app.Bind("ctrl+f", app.StartSearch)
	app.Bind("ctrl+o", func() {
		for _, c := range tools {
			c.Toggle()
		}
	})
	app.Bind("ctrl+t", func() {
		if app.Mode() == tui.ModeFullscreen {
			app.SetMode(tui.ModeInline)
		} else {
			app.SetMode(tui.ModeFullscreen)
		}
		refreshStatus()
	})
	app.Bind("ctrl+d", func() {
		if app.Theme().Name == "dark" {
			app.SetTheme(tui.DefaultLight())
		} else {
			app.SetTheme(tui.DefaultDark())
		}
		refreshStatus()
	})

	_ = app.Run(context.Background())
}
