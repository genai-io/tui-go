package widget

import (
	"strings"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/theme"
)

// CodeHighlighter optionally syntax-highlights a fenced code block's source
// lines. When nil, Markdown renders code lines in the theme's muted/text style.
type CodeHighlighter func(lang, code string, th *theme.Theme) []string

// MarkdownOptions configures a streaming-friendly Markdown component.
type MarkdownOptions struct {
	CodeHighlighter CodeHighlighter
	PadX            int
}

type mdBlockCacheKey struct {
	raw          string
	width        int
	themeVersion uint64
}

// Markdown renders CommonMark-style prose, headings, lists, blockquotes,
// inline styles, OSC 8 links, fenced code blocks, and width-adaptive tables.
//
// Each top-level block is cached independently by (content, width, theme.Version),
// so streaming updates via Append or SetText only re-render the trailing block.
type Markdown struct {
	tui.Cache
	source      string
	highlighter CodeHighlighter
	padX        int
	blockCache  map[mdBlockCacheKey][]string
}

// NewMarkdown creates a Markdown component.
func NewMarkdown(opts MarkdownOptions) *Markdown {
	return &Markdown{
		highlighter: opts.CodeHighlighter,
		padX:        max(0, opts.PadX),
		blockCache:  make(map[mdBlockCacheKey][]string),
	}
}

func (m *Markdown) Text() string { return m.source }

func (m *Markdown) SetText(text string) {
	if m.source == text {
		return
	}
	m.source = text
	m.Invalidate()
}

// Append adds a streaming delta to the Markdown document.
func (m *Markdown) Append(delta string) {
	if delta == "" {
		return
	}
	m.source += delta
	m.Invalidate()
}

func (m *Markdown) Render(ctx tui.RenderContext, width int) tui.Lines {
	return m.Cache.Render(ctx, width, func(w int) []string {
		th := ctx.ThemeOrDefault()
		innerW := max(1, w-2*m.padX)
		pad := strings.Repeat(" ", m.padX)

		blocks := splitMarkdownBlocks(m.source)
		if len(blocks) == 0 {
			return []string{}
		}

		// Bound cache growth across long sessions.
		if len(m.blockCache) > 512 {
			clear(m.blockCache)
		}

		var out []string
		for i, blk := range blocks {
			if i > 0 {
				out = append(out, "")
			}
			key := mdBlockCacheKey{raw: blk.raw, width: innerW, themeVersion: th.Version}
			rendered, ok := m.blockCache[key]
			if !ok {
				rendered = renderMarkdownBlock(blk, innerW, th, m.highlighter)
				m.blockCache[key] = rendered
			}
			for _, line := range rendered {
				if pad != "" {
					out = append(out, pad+line)
				} else {
					out = append(out, line)
				}
			}
		}
		return out
	})
}

type mdBlockKind uint8

const (
	mdParagraph mdBlockKind = iota
	mdHeading
	mdCodeFence
	mdBlockquote
	mdList
	mdRule
	mdTable
)

type mdBlock struct {
	kind  mdBlockKind
	raw   string
	level int    // heading level 1..6
	lang  string // code fence language
	lines []string
}

func splitMarkdownBlocks(src string) []mdBlock {
	if strings.ContainsRune(src, '\r') {
		src = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(src)
	}
	rawLines := strings.Split(src, "\n")
	var blocks []mdBlock

	i := 0
	for i < len(rawLines) {
		line := rawLines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			i++
			continue
		}

		// 1. Fenced code block (``` or ~~~).
		if fence, lang, ok := parseFenceStart(trimmed); ok {
			start := i
			i++
			var body []string
			for i < len(rawLines) {
				if isFenceEnd(strings.TrimSpace(rawLines[i]), fence) {
					i++
					break
				}
				body = append(body, rawLines[i])
				i++
			}
			blocks = append(blocks, mdBlock{
				kind:  mdCodeFence,
				raw:   strings.Join(rawLines[start:i], "\n"),
				lang:  lang,
				lines: body,
			})
			continue
		}

		// 2. ATX heading (# .. ######).
		if level, text, ok := parseHeading(trimmed); ok {
			blocks = append(blocks, mdBlock{
				kind:  mdHeading,
				raw:   line,
				level: level,
				lines: []string{text},
			})
			i++
			continue
		}

		// 3. Thematic break (---, ***, ___).
		if isHorizontalRule(trimmed) {
			blocks = append(blocks, mdBlock{kind: mdRule, raw: line})
			i++
			continue
		}

		// 4. Pipe table (header row + separator row).
		if i+1 < len(rawLines) && looksLikeTableRow(trimmed) && isTableSeparator(strings.TrimSpace(rawLines[i+1])) {
			start := i
			var rows []string
			for i < len(rawLines) && looksLikeTableRow(strings.TrimSpace(rawLines[i])) {
				rows = append(rows, strings.TrimSpace(rawLines[i]))
				i++
			}
			blocks = append(blocks, mdBlock{
				kind:  mdTable,
				raw:   strings.Join(rawLines[start:i], "\n"),
				lines: rows,
			})
			continue
		}

		// 5. Blockquote run (> ...).
		if strings.HasPrefix(trimmed, ">") {
			start := i
			var quoteLines []string
			for i < len(rawLines) {
				t := strings.TrimSpace(rawLines[i])
				if !strings.HasPrefix(t, ">") {
					break
				}
				body := strings.TrimPrefix(t, ">")
				body = strings.TrimPrefix(body, " ")
				quoteLines = append(quoteLines, body)
				i++
			}
			blocks = append(blocks, mdBlock{
				kind:  mdBlockquote,
				raw:   strings.Join(rawLines[start:i], "\n"),
				lines: quoteLines,
			})
			continue
		}

		// 6. List run (- / * / + / 1.).
		if _, _, ok := parseListItem(line); ok {
			start := i
			var listLines []string
			for i < len(rawLines) {
				cur := rawLines[i]
				if strings.TrimSpace(cur) == "" {
					break
				}
				if _, _, isItem := parseListItem(cur); isItem || strings.HasPrefix(cur, "  ") || strings.HasPrefix(cur, "\t") {
					listLines = append(listLines, cur)
					i++
					continue
				}
				break
			}
			blocks = append(blocks, mdBlock{
				kind:  mdList,
				raw:   strings.Join(rawLines[start:i], "\n"),
				lines: listLines,
			})
			continue
		}

		// 7. Paragraph: collect until blank line or next structural block.
		start := i
		var para []string
		for i < len(rawLines) {
			cur := rawLines[i]
			t := strings.TrimSpace(cur)
			if t == "" {
				break
			}
			if i > start {
				if _, _, ok := parseFenceStart(t); ok {
					break
				}
				if _, _, ok := parseHeading(t); ok {
					break
				}
				if isHorizontalRule(t) || strings.HasPrefix(t, ">") {
					break
				}
				if _, _, ok := parseListItem(cur); ok {
					break
				}
			}
			para = append(para, t)
			i++
		}
		blocks = append(blocks, mdBlock{
			kind:  mdParagraph,
			raw:   strings.Join(rawLines[start:i], "\n"),
			lines: para,
		})
	}
	return blocks
}

func renderMarkdownBlock(blk mdBlock, width int, th *theme.Theme, highlighter CodeHighlighter) []string {
	switch blk.kind {
	case mdHeading:
		text := renderInline(blk.lines[0], th)
		st := th.Style().Bold()
		switch blk.level {
		case 1:
			st = st.Fg(th.Accent).Underline()
		case 2:
			st = st.Fg(th.Accent)
		default:
			st = st.Fg(th.TextBright)
		}
		return ansi.Wrap(styleLines(ansi.Strip(text), st.Render), width)

	case mdRule:
		return []string{th.Fg(th.Border, strings.Repeat("─", max(1, width)))}

	case mdBlockquote:
		prefix := th.Fg(th.Border, "│ ")
		innerW := max(1, width-2)
		joined := renderInline(strings.Join(blk.lines, " "), th)
		muted := func(line string) string { return th.Fg(th.Muted, line) }
		wrapped := ansi.Wrap(styleLines(ansi.Strip(joined), muted), innerW)
		out := make([]string, len(wrapped))
		for i, l := range wrapped {
			out[i] = prefix + l
		}
		return out

	case mdCodeFence:
		code := strings.Join(blk.lines, "\n")
		var codeLines []string
		if highlighter != nil {
			codeLines = highlighter(blk.lang, code, th)
		} else {
			codeLines = make([]string, len(blk.lines))
			for i, l := range blk.lines {
				codeLines[i] = th.Fg(th.Text, l)
			}
		}
		innerW := max(1, width-2)
		var out []string
		if blk.lang != "" {
			header := th.Fg(th.Dim, "  "+blk.lang)
			out = append(out, ansi.Truncate(header, width, "…"))
		}
		for _, cl := range codeLines {
			for _, wline := range ansi.Wrap(cl, innerW) {
				out = append(out, th.Fg(th.Border, "│ ")+wline)
			}
		}
		if len(out) == 0 {
			out = append(out, th.Fg(th.Border, "│ "))
		}
		return out

	case mdList:
		var out []string
		for _, rawLine := range blk.lines {
			indent, marker, body, ok := parseListItemFull(rawLine)
			if !ok {
				out = append(out, ansi.Wrap(renderInline(strings.TrimSpace(rawLine), th), width)...)
				continue
			}
			bullet := strings.Repeat(" ", indent) + th.Fg(th.Accent, marker) + " "
			bulletW := indent + ansi.Width(marker) + 1
			contIndent := strings.Repeat(" ", min(bulletW, max(0, width-1)))
			innerW := max(1, width-bulletW)
			wrapped := ansi.Wrap(renderInline(body, th), innerW)
			for j, wl := range wrapped {
				if j == 0 {
					out = append(out, bullet+wl)
				} else {
					out = append(out, contIndent+wl)
				}
			}
		}
		return out

	case mdTable:
		return renderMarkdownTable(blk.lines, width, th)

	default: // mdParagraph
		text := renderInline(strings.Join(blk.lines, " "), th)
		return ansi.Wrap(text, width)
	}
}

// renderInline parses **bold**, *italic*, `code`, ~~strike~~, [label](url),
// and <br> hard breaks, which it returns as "\n". Styles never span a break,
// so every returned line carries its own.
func renderInline(s string, th *theme.Theme) string {
	lines := splitLineBreaks(s)
	for i, line := range lines {
		lines[i] = renderInlineLine(line, th)
	}
	return strings.Join(lines, "\n")
}

// splitLineBreaks splits s at each <br>, <br/> or <br /> tag (any case) outside
// code spans. Table cells and list items have no Markdown syntax for a hard
// break, so models write the HTML tag instead.
func splitLineBreaks(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); {
		switch s[i] {
		case '`':
			if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
				i += end + 2
				continue
			}
		case '<':
			if n := lineBreakTagLen(s[i:]); n > 0 {
				lines = append(lines, strings.TrimRight(s[start:i], " "))
				i += n
				for i < len(s) && s[i] == ' ' {
					i++
				}
				start = i
				continue
			}
		}
		i++
	}
	return append(lines, s[start:])
}

// lineBreakTagLen returns the length of the <br> tag starting s, or 0.
func lineBreakTagLen(s string) int {
	if len(s) < 4 || !strings.EqualFold(s[:3], "<br") {
		return 0
	}
	i := 3
	for i < len(s) && s[i] == ' ' {
		i++
	}
	if i < len(s) && s[i] == '/' {
		i++
	}
	if i < len(s) && s[i] == '>' {
		return i + 1
	}
	return 0
}

// styleLines applies style to each line of s on its own, so a style survives
// wrapping and row-by-row rendering.
func styleLines(s string, style func(string) string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = style(line)
	}
	return strings.Join(lines, "\n")
}

// renderInlineLine renders the inline styles of one line of text.
func renderInlineLine(s string, th *theme.Theme) string {
	var b strings.Builder
	i := 0
	for i < len(s) {
		// Inline code `...`
		if s[i] == '`' {
			if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
				code := s[i+1 : i+1+end]
				b.WriteString(th.Style().Fg(th.Accent).Bg(th.SurfaceBg).Render(" " + code + " "))
				i += end + 2
				continue
			}
		}
		// Link [label](url)
		if s[i] == '[' {
			if closeBr := strings.IndexByte(s[i+1:], ']'); closeBr >= 0 {
				after := i + 1 + closeBr + 1
				if after < len(s) && s[after] == '(' {
					if closePar := strings.IndexByte(s[after+1:], ')'); closePar >= 0 {
						label := s[i+1 : i+1+closeBr]
						url := s[after+1 : after+1+closePar]
						styled := th.Style().Fg(th.Accent).Underline().Render(label)
						b.WriteString(ansi.Hyperlink(styled, url))
						i = after + 1 + closePar + 1
						continue
					}
				}
			}
		}
		// Bold **...**
		if i+1 < len(s) && s[i] == '*' && s[i+1] == '*' {
			if end := strings.Index(s[i+2:], "**"); end > 0 {
				b.WriteString(th.Style().Fg(th.TextBright).Bold().Render(s[i+2 : i+2+end]))
				i += end + 4
				continue
			}
		}
		// Strikethrough ~~...~~
		if i+1 < len(s) && s[i] == '~' && s[i+1] == '~' {
			if end := strings.Index(s[i+2:], "~~"); end > 0 {
				b.WriteString(th.Style().Fg(th.Dim).Faint().Render(s[i+2 : i+2+end]))
				i += end + 4
				continue
			}
		}
		// Italic *...*
		if s[i] == '*' {
			if end := strings.IndexByte(s[i+1:], '*'); end > 0 {
				b.WriteString(th.Style().Fg(th.Text).Italic().Render(s[i+1 : i+1+end]))
				i += end + 2
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func renderMarkdownTable(rawRows []string, width int, th *theme.Theme) []string {
	if len(rawRows) < 2 {
		return nil
	}
	header := splitTableCells(rawRows[0])
	cols := len(header)
	if cols == 0 {
		return nil
	}
	var body [][]string
	for _, r := range rawRows[2:] {
		cells := splitTableCells(r)
		for len(cells) < cols {
			cells = append(cells, "")
		}
		body = append(body, cells[:cols])
	}

	// Measure natural column widths.
	colW := make([]int, cols)
	for c, h := range header {
		colW[c] = max(1, linesWidth(renderInline(h, th)))
	}
	for _, row := range body {
		for c, cell := range row {
			colW[c] = max(colW[c], linesWidth(renderInline(cell, th)))
		}
	}

	// Shrink widest columns proportionally so the full bordered table never exceeds width.
	// Overhead: 1 left border + cols*(2 cell padding + 1 right border) = 3*cols + 1.
	overhead := 3*cols + 1
	avail := max(cols, width-overhead)
	total := 0
	for _, cw := range colW {
		total += cw
	}
	for total > avail {
		widest := 0
		for c := 1; c < cols; c++ {
			if colW[c] > colW[widest] {
				widest = c
			}
		}
		if colW[widest] <= 1 {
			break
		}
		colW[widest]--
		total--
	}

	border := func(s string) string { return th.Fg(th.Border, s) }
	ruleRow := func(left, mid, right string) string {
		parts := make([]string, cols)
		for c, cw := range colW {
			parts[c] = strings.Repeat("─", cw+2)
		}
		return border(left + strings.Join(parts, mid) + right)
	}
	dataRow := func(cells []string, isHeader bool) []string {
		wrappedCells := make([][]string, cols)
		maxLines := 1
		for c, cell := range cells {
			rendered := renderInline(cell, th)
			if isHeader {
				rendered = styleLines(ansi.Strip(rendered), th.Style().Fg(th.TextBright).Bold().Render)
			}
			wl := ansi.Wrap(rendered, colW[c])
			wrappedCells[c] = wl
			maxLines = max(maxLines, len(wl))
		}
		rows := make([]string, maxLines)
		for lineIdx := 0; lineIdx < maxLines; lineIdx++ {
			var sb strings.Builder
			sb.WriteString(border("│"))
			for c := 0; c < cols; c++ {
				text := ""
				if lineIdx < len(wrappedCells[c]) {
					text = wrappedCells[c][lineIdx]
				}
				sb.WriteByte(' ')
				sb.WriteString(ansi.PadRight(text, colW[c]))
				sb.WriteString(ansi.SegmentReset)
				sb.WriteByte(' ')
				sb.WriteString(border("│"))
			}
			rows[lineIdx] = sb.String()
		}
		return rows
	}

	var out []string
	out = append(out, ruleRow("┌", "┬", "┐"))
	out = append(out, dataRow(header, true)...)
	out = append(out, ruleRow("├", "┼", "┤"))
	for _, row := range body {
		out = append(out, dataRow(row, false)...)
	}
	out = append(out, ruleRow("└", "┴", "┘"))
	return out
}

// linesWidth is the visible width of the widest line of s.
func linesWidth(s string) int {
	w := 0
	for line := range strings.SplitSeq(s, "\n") {
		w = max(w, ansi.Width(line))
	}
	return w
}

func parseFenceStart(trimmed string) (fence, lang string, ok bool) {
	if strings.HasPrefix(trimmed, "```") {
		return "```", strings.TrimSpace(trimmed[3:]), true
	}
	if strings.HasPrefix(trimmed, "~~~") {
		return "~~~", strings.TrimSpace(trimmed[3:]), true
	}
	return "", "", false
}

func isFenceEnd(trimmed, fence string) bool {
	return strings.HasPrefix(trimmed, fence) && strings.TrimSpace(trimmed[len(fence):]) == ""
}

func parseHeading(trimmed string) (level int, text string, ok bool) {
	for level < len(trimmed) && level < 6 && trimmed[level] == '#' {
		level++
	}
	if level == 0 || level >= len(trimmed) || trimmed[level] != ' ' {
		return 0, "", false
	}
	return level, strings.TrimSpace(trimmed[level+1:]), true
}

func isHorizontalRule(trimmed string) bool {
	if len(trimmed) < 3 {
		return false
	}
	ch := trimmed[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	count := 0
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] == ch {
			count++
		} else if trimmed[i] != ' ' {
			return false
		}
	}
	return count >= 3
}

func parseListItem(line string) (marker, body string, ok bool) {
	_, marker, body, ok = parseListItemFull(line)
	return marker, body, ok
}

func parseListItemFull(line string) (indent int, marker, body string, ok bool) {
	for indent < len(line) && line[indent] == ' ' {
		indent++
	}
	rest := line[indent:]
	if len(rest) >= 2 && (rest[0] == '-' || rest[0] == '*' || rest[0] == '+') && rest[1] == ' ' {
		return indent, "•", rest[2:], true
	}
	j := 0
	for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
		j++
	}
	if j > 0 && j+1 < len(rest) && rest[j] == '.' && rest[j+1] == ' ' {
		return indent, rest[:j+1], rest[j+2:], true
	}
	return 0, "", "", false
}

func looksLikeTableRow(trimmed string) bool {
	return strings.Contains(trimmed, "|")
}

func isTableSeparator(trimmed string) bool {
	if !strings.Contains(trimmed, "|") || !strings.Contains(trimmed, "-") {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		switch trimmed[i] {
		case '|', '-', ':', ' ':
		default:
			return false
		}
	}
	return true
}

func splitTableCells(row string) []string {
	row = strings.TrimSpace(row)
	row = strings.TrimPrefix(row, "|")
	row = strings.TrimSuffix(row, "|")
	parts := strings.Split(row, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}
