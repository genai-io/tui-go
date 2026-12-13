// Command chat demonstrates tui-go's Pi-inspired architecture:
//   - Declarative VStack + ScrollView + Editor + responsive StatusBar
//   - Overlay command palette (Ctrl+P) composited directly over the live transcript
//   - Runtime Fullscreen (AltScreen) <-> Inline (MainScreen) toggle (Ctrl+T)
//   - Runtime Dark <-> Light theme switch (Ctrl+D)
//   - Hardware cursor / IME alignment inside both the main Editor and Overlay search
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/term"
	"github.com/genai-io/tui-go/theme"
	"github.com/genai-io/tui-go/widget"
)

func main() {
	doc := tui.NewContainer(
		widget.NewThemedText(func(th *theme.Theme) string {
			return th.Style().Fg(th.Accent).Bold().Render("tui-go") +
				th.Fg(th.Muted, "  ·  Pi-inspired Go TUI demo  (Ctrl+P commands · Ctrl+T mode · Ctrl+D theme · Ctrl+C quit)")
		}, 1, 0),
		widget.NewSpacer(1),
	)

	transcript := tui.NewScrollView(doc, tui.ScrollViewOptions{
		Follow:    tui.FollowEnd,
		Primary:   true,
		Scrollbar: tui.ScrollbarAuto,
	})

	var app *tui.Engine
	statusBar := widget.NewStatusBar()
	spinner := widget.NewSpinner("")
	spinnerActive := false

	refreshStatus := func() {
		modeLabel := "fullscreen"
		if app.Mode() == tui.ModeInline {
			modeLabel = "inline"
		}
		statusBar.SetLeft(func(th *theme.Theme) string {
			return " " + th.Style().Fg(th.Success).Bold().Render("● "+modeLabel) +
				th.Fg(th.Dim, "  "+app.Theme().Name)
		})
		statusBar.SetSegments(
			widget.StatusSegment{Priority: 1, Text: func(th *theme.Theme) string { return th.Fg(th.Muted, "Ctrl+P palette") }},
			widget.StatusSegment{Priority: 2, Text: func(th *theme.Theme) string { return th.Fg(th.Dim, "Ctrl+F search") }},
			widget.StatusSegment{Priority: 3, Text: func(th *theme.Theme) string { return th.Fg(th.Dim, "Ctrl+T mode") }},
			widget.StatusSegment{Priority: 4, Text: func(th *theme.Theme) string { return th.Fg(th.Dim, "Ctrl+D theme") }},
		)
	}

	var editor *widget.Editor
	editor = widget.NewEditor(widget.EditorOptions{
		Prompt:      "❯ ",
		Placeholder: "Type a message and press Enter (Shift+Enter / Ctrl+J for newline)…",
		OnSubmit: func(text string) {
			trimmed := strings.TrimSpace(text)
			if trimmed == "" {
				return
			}
			editor.AddHistory(trimmed)
			editor.SetText("")

			doc.Add(widget.NewThemedText(func(th *theme.Theme) string {
				return ansi.PromptStartMarker + th.Style().Fg(th.Focus).Bold().Render("❯ ") + th.Fg(th.TextBright, trimmed)
			}, 1, 0))
			doc.Add(widget.NewSpacer(1))

			// Simulate an async streaming Markdown reply from a background goroutine.
			reply := widget.NewMarkdown(widget.MarkdownOptions{PadX: 1})
			doc.Add(reply)
			doc.Add(widget.NewSpacer(1))
			transcript.ScrollToEnd()

			spinnerActive = true
			spinner.SetLabel("Streaming reply…")
			app.RequestRender()

			go func(prompt string) {
				full := fmt.Sprintf(
					"Received **%s**.\n\n- Line-based diff + `DEC 2026` sync output\n- CJK 宽字符排版 & [OSC 8 links](https://github.com/genai-io/tui-go)\n\n| Feature | Status |\n| --- | --- |\n| Flex Layout | Ready |\n| Overlays + IME | Ready |",
					prompt,
				)
				chunks := strings.Split(full, " ")
				var acc strings.Builder
				for i, w := range chunks {
					time.Sleep(35 * time.Millisecond)
					if i > 0 {
						acc.WriteByte(' ')
					}
					acc.WriteString(w)
					snapshot := acc.String()
					app.Post(func() {
						spinner.Tick()
						reply.SetText(snapshot)
						app.RequestRender()
					})
				}
				app.Post(func() {
					spinnerActive = false
					spinner.SetLabel("")
					app.RequestRender()
				})
			}(trimmed)
		},
	})

	dock := tui.NewVStack(
		tui.Flex(spinner, tui.Visible(func(_ term.Size) bool { return spinnerActive })),
		tui.Flex(widget.NewRule(), tui.Shrink(0), tui.MinSize(1)),
		tui.Flex(editor, tui.Shrink(1), tui.MinSize(1), tui.MaxSize(6)),
		tui.Flex(widget.NewRule(), tui.Shrink(0), tui.MinSize(1)),
		tui.Flex(statusBar, tui.Shrink(1), tui.MinSize(1)),
	)

	root := tui.NewVStack(
		tui.Flex(transcript, tui.Basis(0), tui.Grow(1), tui.Shrink(1), tui.MinSize(1)),
		tui.Flex(dock, tui.BasisAuto(), tui.Shrink(1), tui.MinSize(1)),
	)

	app = tui.New(tui.Options{
		Mode:       tui.ModeFullscreen,
		ExitOutput: tui.ExitDumpTranscript,
		Theme:      theme.DefaultDark(),
		OnColorScheme: func(dark bool) {
			if dark {
				app.SetTheme(theme.DefaultDark())
			} else {
				app.SetTheme(theme.DefaultLight())
			}
			refreshStatus()
		},
	})
	refreshStatus()
	app.SetRoot(root)
	app.SetFocus(editor)

	var paletteHandle *tui.OverlayHandle
	openPalette := func() {
		if paletteHandle != nil {
			paletteHandle.Hide()
			paletteHandle = nil
			return
		}
		list := widget.NewSelectList(widget.SelectListOptions{
			Searchable: true,
			MaxVisible: 6,
			Items: []widget.SelectItem{
				{Label: "Toggle Fullscreen / Inline Mode", Value: "mode", Description: "Ctrl+T"},
				{Label: "Switch Dark / Light Theme", Value: "theme", Description: "Ctrl+D"},
				{Label: "Scroll To Top", Value: "top", Description: "Jump to start of transcript"},
				{Label: "Scroll To Bottom", Value: "bottom", Description: "Resume follow-end"},
				{Label: "Clear Transcript", Value: "clear", Description: "Remove messages"},
				{Label: "Quit", Value: "quit", Description: "Exit and dump transcript"},
			},
			OnSelect: func(it widget.SelectItem) {
				paletteHandle.Hide()
				paletteHandle = nil
				switch it.Value {
				case "mode":
					if app.Mode() == tui.ModeFullscreen {
						app.SetMode(tui.ModeInline)
					} else {
						app.SetMode(tui.ModeFullscreen)
					}
					refreshStatus()
				case "theme":
					if app.Theme().Appearance == theme.AppearanceDark {
						app.SetTheme(theme.DefaultLight())
					} else {
						app.SetTheme(theme.DefaultDark())
					}
					refreshStatus()
				case "top":
					transcript.ScrollToStart()
					app.RequestViewRender()
				case "bottom":
					transcript.ScrollToEnd()
					app.RequestViewRender()
				case "clear":
					doc.Clear()
					app.RequestRender()
				case "quit":
					app.Stop()
				}
			},
			OnCancel: func() {
				paletteHandle.Hide()
				paletteHandle = nil
			},
		})
		modal := widget.NewBox(list, widget.BoxOptions{
			Title:  "Command Palette",
			Border: widget.BorderRounded,
			PadX:   1,
		})
		paletteHandle = app.ShowOverlay(modal, tui.OverlayOptions{
			Anchor:    tui.AnchorCenter,
			Width:     tui.Percent(60),
			MinWidth:  36,
			MaxHeight: tui.Percent(70),
			Margin:    tui.UniformMargin(1),
		})
	}

	app.AddKeyListener(func(e term.KeyEvent) tui.KeyResult {
		switch e.String() {
		case "ctrl+c":
			return tui.KeyResult{Handled: true, Quit: true}
		case "ctrl+f":
			app.StartSearch()
			return tui.KeyResult{Handled: true, Render: true}
		case "ctrl+p":
			openPalette()
			return tui.KeyResult{Handled: true, Render: true}
		case "ctrl+t":
			if app.Mode() == tui.ModeFullscreen {
				app.SetMode(tui.ModeInline)
			} else {
				app.SetMode(tui.ModeFullscreen)
			}
			refreshStatus()
			return tui.KeyResult{Handled: true, Render: true}
		case "ctrl+d":
			if app.Theme().Appearance == theme.AppearanceDark {
				app.SetTheme(theme.DefaultLight())
			} else {
				app.SetTheme(theme.DefaultDark())
			}
			refreshStatus()
			return tui.KeyResult{Handled: true, Render: true}
		}
		return tui.KeyResult{}
	})

	if err := app.Run(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "tui error: %v\n", err)
		os.Exit(1)
	}
}
