package widget

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/genai-io/tui-go"
	"github.com/genai-io/tui-go/ansi"
	"github.com/genai-io/tui-go/theme"
)

// CodeHighlighter optionally syntax-highlights a fenced code block's source
// lines. When nil, Markdown renders code lines in the theme's muted/text style.
type CodeHighlighter func(lang, code string, th *theme.Theme) []string

// InlineCodeStyler returns the style applied to inline `code` spans.
// When nil, Markdown renders inline code with the theme's Accent foreground
// and no background fill or extra surrounding padding spaces.
type InlineCodeStyler func(th *theme.Theme) theme.Style

// MarkdownOptions configures a streaming-friendly Markdown component.
type MarkdownOptions struct {
	CodeHighlighter CodeHighlighter
	InlineCodeStyle InlineCodeStyler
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
	tui.Node
	source          string
	highlighter     CodeHighlighter
	inlineCodeStyle InlineCodeStyler
	padX            int
	blockCache      map[mdBlockCacheKey][]string
}

// NewMarkdown creates a Markdown component.
func NewMarkdown(opts MarkdownOptions) *Markdown {
	return &Markdown{
		highlighter:     opts.CodeHighlighter,
		inlineCodeStyle: opts.InlineCodeStyle,
		padX:            max(0, opts.PadX),
		blockCache:      make(map[mdBlockCacheKey][]string),
	}
}

func (m *Markdown) Text() string { return m.source }

func (m *Markdown) SetText(text string) {
	if m.source == text {
		return
	}
	m.source = text
	m.Changed()
}

// Append adds a streaming delta to the Markdown document.
func (m *Markdown) Append(delta string) {
	if delta == "" {
		return
	}
	m.source += delta
	m.Changed()
}

func (m *Markdown) Render(ctx tui.RenderContext, width int) []string {
	return m.Cache(ctx, width, func(w int) []string {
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
				rendered = renderMarkdownBlock(blk, innerW, th, m.highlighter, m.inlineCodeStyle)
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
		if fenceChar, fenceLen, lang, ok := parseFenceStart(trimmed); ok {
			start := i
			i++
			var body []string
			for i < len(rawLines) {
				if isFenceEnd(strings.TrimSpace(rawLines[i]), fenceChar, fenceLen) {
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
				if _, _, _, ok := parseFenceStart(t); ok {
					break
				}
				if _, _, ok := parseHeading(t); ok {
					break
				}
				if isHorizontalRule(t) || strings.HasPrefix(t, ">") {
					break
				}
				if i+1 < len(rawLines) && looksLikeTableRow(t) && isTableSeparator(strings.TrimSpace(rawLines[i+1])) {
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

func renderMarkdownBlock(blk mdBlock, width int, th *theme.Theme, highlighter CodeHighlighter, codeStyle InlineCodeStyler) []string {
	return renderMarkdownBlockWithFlags(blk, width, th, highlighter, codeStyle, inlineFlags{})
}

func renderMarkdownBlockWithFlags(blk mdBlock, width int, th *theme.Theme, highlighter CodeHighlighter, codeStyle InlineCodeStyler, base inlineFlags) []string {
	switch blk.kind {
	case mdHeading:
		headingFlags := base
		headingFlags.bold = true
		switch blk.level {
		case 1:
			headingFlags.baseFg = th.Accent
			headingFlags.underline = true
		case 2:
			headingFlags.baseFg = th.Accent
		default:
			headingFlags.baseFg = th.TextBright
		}
		text := renderInlineWithFlags(blk.lines[0], th, codeStyle, headingFlags)
		return ansi.Wrap(text, width)

	case mdRule:
		return []string{th.Fg(th.Border, strings.Repeat("─", max(1, width)))}

	case mdBlockquote:
		prefix := th.Fg(th.Border, "│ ")
		innerBlocks := splitMarkdownBlocks(strings.Join(blk.lines, "\n"))
		if len(innerBlocks) == 0 {
			return []string{ansi.Truncate(prefix, width, "")}
		}
		quoteFlags := base
		if !quoteFlags.baseFg.Set {
			quoteFlags.baseFg = th.Muted
		}
		if width <= 2 {
			var out []string
			for i, inner := range innerBlocks {
				if i > 0 {
					out = append(out, "")
				}
				out = append(out, renderMarkdownBlockWithFlags(inner, width, th, highlighter, codeStyle, quoteFlags)...)
			}
			return out
		}
		innerW := width - 2
		var out []string
		for i, inner := range innerBlocks {
			if i > 0 {
				out = append(out, prefix)
			}
			for _, l := range renderMarkdownBlockWithFlags(inner, innerW, th, highlighter, codeStyle, quoteFlags) {
				out = append(out, prefix+l)
			}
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
		lastContW := 0
		for _, rawLine := range blk.lines {
			indent, marker, body, kind, ok := parseListItemFull(rawLine)
			if !ok {
				contW := lastContW
				if contW == 0 {
					contW = leadingIndentWidth(rawLine)
				}
				contW = min(contW, max(0, width-1))
				contIndent := strings.Repeat(" ", contW)
				innerW := max(1, width-contW)
				wrapped := ansi.Wrap(renderInlineWithFlags(strings.TrimSpace(rawLine), th, codeStyle, base), innerW)
				for _, wl := range wrapped {
					out = append(out, contIndent+wl)
				}
				continue
			}
			var markerColor theme.Color
			switch kind {
			case listMarkerTaskOpen:
				markerColor = th.Dim
			case listMarkerTaskDone:
				markerColor = th.Success
			default:
				markerColor = th.Accent
			}
			bullet := strings.Repeat(" ", indent) + th.Fg(markerColor, marker) + " "
			bulletW := indent + ansi.Width(marker) + 1
			lastContW = bulletW
			contIndent := strings.Repeat(" ", min(bulletW, max(0, width-1)))
			innerW := max(1, width-bulletW)
			wrapped := ansi.Wrap(renderInlineWithFlags(body, th, codeStyle, base), innerW)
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
		return renderMarkdownTable(blk.lines, width, th, codeStyle, base)

	default: // mdParagraph
		text := renderInlineWithFlags(strings.Join(blk.lines, " "), th, codeStyle, base)
		return ansi.Wrap(text, width)
	}
}

// renderInline parses **bold**, __bold__, *italic*, _italic_, `code`, ~~strike~~,
// [label](url), ![alt](url), <https://...>, backslash escapes, and <br> hard breaks.
func renderInline(s string, th *theme.Theme, codeStyle InlineCodeStyler) string {
	return renderInlineWithFlags(s, th, codeStyle, inlineFlags{})
}

func renderInlineWithFlags(s string, th *theme.Theme, codeStyle InlineCodeStyler, flags inlineFlags) string {
	lines := splitLineBreaks(s)
	for i, line := range lines {
		lines[i] = renderInlineLine(line, th, codeStyle, flags)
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
		case '\\':
			if i+1 < len(s) && isASCIIPunct(s[i+1]) {
				i += 2
				continue
			}
		case '`':
			if _, adv, ok := findCodeSpan(s[i:]); ok {
				i += adv
				continue
			}
			for i < len(s) && s[i] == '`' {
				i++
			}
			continue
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

type inlineFlags struct {
	bold      bool
	italic    bool
	faint     bool
	link      bool
	underline bool
	baseFg    theme.Color
}

func resolveInlineCodeStyle(th *theme.Theme, styler InlineCodeStyler) theme.Style {
	if styler != nil {
		return styler(th)
	}
	return th.Style().Fg(th.Accent)
}

func applyInlineFlags(st theme.Style, flags inlineFlags) theme.Style {
	if flags.bold {
		st = st.Bold()
	}
	if flags.italic {
		st = st.Italic()
	}
	if flags.faint {
		st = st.Faint()
	}
	if flags.link || flags.underline {
		st = st.Underline()
	}
	return st
}

func renderInlineText(seg string, th *theme.Theme, flags inlineFlags) string {
	if seg == "" {
		return ""
	}
	if !flags.bold && !flags.italic && !flags.faint && !flags.link && !flags.underline && !flags.baseFg.Set {
		return seg
	}
	var st theme.Style
	switch {
	case flags.link:
		st = th.Style().Fg(th.Accent)
	case flags.faint:
		st = th.Style().Fg(th.Dim)
	case flags.baseFg.Set:
		st = th.Style().Fg(flags.baseFg)
	case flags.bold:
		st = th.Style().Fg(th.TextBright)
	default:
		st = th.Style().Fg(th.Text)
	}
	return applyInlineFlags(st, flags).Render(seg)
}

func isASCIIPunct(b byte) bool {
	return (b >= '!' && b <= '/') ||
		(b >= ':' && b <= '@') ||
		(b >= '[' && b <= '`') ||
		(b >= '{' && b <= '~')
}

func isInlineSpace(b byte) bool {
	return b == ' ' || b == '\t'
}

func isControlByte(b byte) bool {
	return b < 0x20 || b == 0x7f
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func prevIsWordRune(s string, i int) bool {
	if i <= 0 {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return isWordRune(r)
}

func nextIsWordRune(s string, i int) bool {
	if i >= len(s) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return isWordRune(r)
}

// findCodeSpan parses a CommonMark backtick code span starting at s[0] == '`'.
// It supports single and multi-backtick delimiters (e.g. ``foo `bar` ``).
func findCodeSpan(s string) (code string, advance int, ok bool) {
	if len(s) == 0 || s[0] != '`' {
		return "", 0, false
	}
	n := 0
	for n < len(s) && s[n] == '`' {
		n++
	}
	i := n
	for i < len(s) {
		if s[i] == '`' {
			start := i
			for i < len(s) && s[i] == '`' {
				i++
			}
			if i-start == n {
				inner := s[n:start]
				if len(inner) >= 2 && inner[0] == ' ' && inner[len(inner)-1] == ' ' && strings.Trim(inner, " ") != "" {
					inner = inner[1 : len(inner)-1]
				}
				return inner, i, true
			}
			continue
		}
		i++
	}
	return "", 0, false
}

// findClosingDelim returns the byte index in s of delim outside backtick code
// spans and backslash escapes, or -1 if not found.
func findClosingDelim(s, delim string) int {
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]) {
			i += 2
			continue
		}
		if s[i] == '`' {
			if _, adv, ok := findCodeSpan(s[i:]); ok {
				i += adv
				continue
			}
			for i < len(s) && s[i] == '`' {
				i++
			}
			continue
		}
		if s[i] == '!' && i+1 < len(s) && s[i+1] == '[' {
			if _, _, adv, ok := findInlineLink(s[i+1:]); ok {
				i += 1 + adv
				continue
			}
		}
		if s[i] == '[' {
			if _, _, adv, ok := findInlineLink(s[i:]); ok {
				i += adv
				continue
			}
		}
		if s[i] == '<' {
			if _, adv, ok := findAutolink(s[i:]); ok {
				i += adv
				continue
			}
		}
		if strings.HasPrefix(s[i:], delim) {
			if i == 0 || isInlineSpace(s[i-1]) {
				i++
				continue
			}
			switch delim {
			case "*":
				if (i+1 < len(s) && s[i+1] == '*') || s[i-1] == '*' {
					i++
					continue
				}
			case "**":
				if i+2 < len(s) && s[i+2] == '*' {
					i++
					continue
				}
			case "_":
				if (i+1 < len(s) && s[i+1] == '_') || s[i-1] == '_' || nextIsWordRune(s, i+1) {
					i++
					continue
				}
			case "__":
				if (i+2 < len(s) && s[i+2] == '_') || nextIsWordRune(s, i+2) {
					i++
					continue
				}
			}
			return i
		}
		i++
	}
	return -1
}

func findInlineLink(s string) (label, url string, advance int, ok bool) {
	if len(s) < 4 || s[0] != '[' {
		return "", "", 0, false
	}
	depth := 1
	closeBr := -1
	for i := 1; i < len(s); {
		switch s[i] {
		case '\\':
			if i+1 < len(s) && isASCIIPunct(s[i+1]) {
				i += 2
				continue
			}
		case '`':
			if _, adv, found := findCodeSpan(s[i:]); found {
				i += adv
				continue
			}
			for i < len(s) && s[i] == '`' {
				i++
			}
			continue
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				closeBr = i
			}
		}
		if closeBr >= 0 {
			break
		}
		i++
	}
	if closeBr < 0 {
		return "", "", 0, false
	}
	after := closeBr + 1
	if after >= len(s) || s[after] != '(' {
		return "", "", 0, false
	}
	parenDepth := 1
	for j := after + 1; j < len(s); {
		if isControlByte(s[j]) {
			return "", "", 0, false
		}
		switch s[j] {
		case '\\':
			if j+1 < len(s) && isASCIIPunct(s[j+1]) {
				j += 2
				continue
			}
		case '(':
			parenDepth++
		case ')':
			parenDepth--
			if parenDepth == 0 {
				return s[1:closeBr], unescapeASCIIPunct(s[after+1 : j]), j + 1, true
			}
		}
		j++
	}
	return "", "", 0, false
}

func unescapeASCIIPunct(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]) {
			b.WriteByte(s[i+1])
			i += 2
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func findAutolink(s string) (url string, advance int, ok bool) {
	if len(s) < 10 || s[0] != '<' {
		return "", 0, false
	}
	lower := strings.ToLower(s[1:min(len(s), 9)])
	var schemeLen int
	switch {
	case strings.HasPrefix(lower, "https://"):
		schemeLen = 8
	case strings.HasPrefix(lower, "http://"):
		schemeLen = 7
	default:
		return "", 0, false
	}
	for i := 1 + schemeLen; i < len(s); i++ {
		if isControlByte(s[i]) {
			return "", 0, false
		}
		switch s[i] {
		case '>':
			if i == 1+schemeLen {
				return "", 0, false
			}
			return s[1:i], i + 1, true
		case ' ', '\t', '<':
			return "", 0, false
		}
	}
	return "", 0, false
}

// renderInlineLine renders the inline styles of one line of text.
func renderInlineLine(s string, th *theme.Theme, codeStyle InlineCodeStyler, flags inlineFlags) string {
	var b strings.Builder
	plainStart := 0
	flushPlain := func(end int) {
		if end > plainStart {
			b.WriteString(renderInlineText(s[plainStart:end], th, flags))
		}
	}
	i := 0
	for i < len(s) {
		// Backslash escape for ASCII punctuation.
		if s[i] == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]) {
			flushPlain(i)
			b.WriteString(renderInlineText(s[i+1:i+2], th, flags))
			i += 2
			plainStart = i
			continue
		}
		// Inline code `...`
		if s[i] == '`' {
			if code, adv, ok := findCodeSpan(s[i:]); ok {
				flushPlain(i)
				st := applyInlineFlags(resolveInlineCodeStyle(th, codeStyle), flags)
				b.WriteString(st.Render(code))
				i += adv
				plainStart = i
				continue
			}
			for i < len(s) && s[i] == '`' {
				i++
			}
			continue
		}
		// Inline image ![alt](url)
		if s[i] == '!' && i+1 < len(s) && s[i+1] == '[' {
			if label, url, adv, ok := findInlineLink(s[i+1:]); ok {
				flushPlain(i)
				next := flags
				next.link = true
				rendered := renderInlineLine(label, th, codeStyle, next)
				if rendered == "" {
					rendered = renderInlineText(url, th, next)
				}
				if rendered != "" {
					if flags.link {
						b.WriteString(rendered)
					} else {
						b.WriteString(ansi.Hyperlink(rendered, url))
					}
				}
				i += 1 + adv
				plainStart = i
				continue
			}
		}
		// Link [label](url)
		if !flags.link && s[i] == '[' {
			if label, url, adv, ok := findInlineLink(s[i:]); ok {
				flushPlain(i)
				next := flags
				next.link = true
				if rendered := renderInlineLine(label, th, codeStyle, next); rendered != "" {
					b.WriteString(ansi.Hyperlink(rendered, url))
				}
				i += adv
				plainStart = i
				continue
			}
		}
		// Autolink <https://...> / <http://...>
		if !flags.link && s[i] == '<' {
			if url, adv, ok := findAutolink(s[i:]); ok {
				flushPlain(i)
				next := flags
				next.link = true
				b.WriteString(ansi.Hyperlink(renderInlineText(url, th, next), url))
				i += adv
				plainStart = i
				continue
			}
		}
		// Skip intraword underscore runs so identifiers like foo__bar_ stay literal.
		if s[i] == '_' && prevIsWordRune(s, i) {
			for i < len(s) && s[i] == '_' {
				i++
			}
			continue
		}
		// Bold **...**
		if i+2 < len(s) && s[i] == '*' && s[i+1] == '*' && !isInlineSpace(s[i+2]) {
			if end := findClosingDelim(s[i+2:], "**"); end > 0 {
				flushPlain(i)
				next := flags
				next.bold = true
				b.WriteString(renderInlineLine(s[i+2:i+2+end], th, codeStyle, next))
				i += end + 4
				plainStart = i
				continue
			}
		}
		// Bold __...__
		if i+2 < len(s) && s[i] == '_' && s[i+1] == '_' && !isInlineSpace(s[i+2]) {
			if end := findClosingDelim(s[i+2:], "__"); end > 0 {
				flushPlain(i)
				next := flags
				next.bold = true
				b.WriteString(renderInlineLine(s[i+2:i+2+end], th, codeStyle, next))
				i += end + 4
				plainStart = i
				continue
			}
		}
		// Strikethrough ~~...~~
		if !flags.faint && i+2 < len(s) && s[i] == '~' && s[i+1] == '~' && !isInlineSpace(s[i+2]) {
			if end := findClosingDelim(s[i+2:], "~~"); end > 0 {
				flushPlain(i)
				next := flags
				next.faint = true
				b.WriteString(renderInlineLine(s[i+2:i+2+end], th, codeStyle, next))
				i += end + 4
				plainStart = i
				continue
			}
		}
		// Italic *...*
		if !flags.italic && s[i] == '*' && i+1 < len(s) && s[i+1] != '*' && !isInlineSpace(s[i+1]) {
			if end := findClosingDelim(s[i+1:], "*"); end > 0 {
				flushPlain(i)
				next := flags
				next.italic = true
				b.WriteString(renderInlineLine(s[i+1:i+1+end], th, codeStyle, next))
				i += end + 2
				plainStart = i
				continue
			}
		}
		// Italic _..._
		if !flags.italic && s[i] == '_' && i+1 < len(s) && s[i+1] != '_' && !isInlineSpace(s[i+1]) {
			if end := findClosingDelim(s[i+1:], "_"); end > 0 {
				flushPlain(i)
				next := flags
				next.italic = true
				b.WriteString(renderInlineLine(s[i+1:i+1+end], th, codeStyle, next))
				i += end + 2
				plainStart = i
				continue
			}
		}
		i++
	}
	flushPlain(len(s))
	return b.String()
}

type tableAlign uint8

const (
	alignLeft tableAlign = iota
	alignCenter
	alignRight
)

func parseTableAlignments(sepRow string, cols int) []tableAlign {
	aligns := make([]tableAlign, cols)
	cells := splitTableCells(sepRow)
	for c := 0; c < cols && c < len(cells); c++ {
		left := strings.HasPrefix(cells[c], ":")
		right := strings.HasSuffix(cells[c], ":")
		switch {
		case left && right:
			aligns[c] = alignCenter
		case right:
			aligns[c] = alignRight
		default:
			aligns[c] = alignLeft
		}
	}
	return aligns
}

func padTableCell(text string, width int, align tableAlign) string {
	if align == alignLeft {
		return ansi.PadRight(text, width)
	}
	w := ansi.Width(text)
	if w >= width {
		return ansi.PadRight(text, width)
	}
	pad := width - w
	if align == alignRight {
		return ansi.Spaces(pad) + text
	}
	left := pad / 2
	return ansi.Spaces(left) + text + ansi.Spaces(pad-left)
}

func renderMarkdownTable(rawRows []string, width int, th *theme.Theme, codeStyle InlineCodeStyler, base inlineFlags) []string {
	if len(rawRows) < 2 {
		return nil
	}
	header := splitTableCells(rawRows[0])
	cols := len(header)
	if cols == 0 {
		return nil
	}
	aligns := parseTableAlignments(rawRows[1], cols)
	var body [][]string
	for _, r := range rawRows[2:] {
		cells := splitTableCells(r)
		for len(cells) < cols {
			cells = append(cells, "")
		}
		body = append(body, cells[:cols])
	}

	hdrFlags := base
	hdrFlags.bold = true
	hdrFlags.baseFg = th.TextBright

	// Measure natural column widths.
	colW := make([]int, cols)
	for c, h := range header {
		colW[c] = max(1, linesWidth(renderInlineWithFlags(h, th, codeStyle, hdrFlags)))
	}
	for _, row := range body {
		for c, cell := range row {
			colW[c] = max(colW[c], linesWidth(renderInlineWithFlags(cell, th, codeStyle, base)))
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
		flags := base
		if isHeader {
			flags = hdrFlags
		}
		for c, cell := range cells {
			rendered := renderInlineWithFlags(cell, th, codeStyle, flags)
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
				sb.WriteString(padTableCell(text, colW[c], aligns[c]))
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

func leadingIndentWidth(s string) int {
	w := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ':
			w++
		case '\t':
			w += 2
		default:
			return w
		}
	}
	return w
}

// linesWidth is the visible width of the widest line of s.
func linesWidth(s string) int {
	w := 0
	for line := range strings.SplitSeq(s, "\n") {
		w = max(w, ansi.Width(line))
	}
	return w
}

func parseFenceStart(trimmed string) (fenceChar byte, fenceLen int, lang string, ok bool) {
	if len(trimmed) < 3 || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0, "", false
	}
	fenceChar = trimmed[0]
	for fenceLen < len(trimmed) && trimmed[fenceLen] == fenceChar {
		fenceLen++
	}
	if fenceLen < 3 {
		return 0, 0, "", false
	}
	lang = strings.TrimSpace(trimmed[fenceLen:])
	if fenceChar == '`' && strings.ContainsRune(lang, '`') {
		return 0, 0, "", false
	}
	return fenceChar, fenceLen, lang, true
}

func isFenceEnd(trimmed string, fenceChar byte, minLen int) bool {
	n := 0
	for n < len(trimmed) && trimmed[n] == fenceChar {
		n++
	}
	return n >= minLen && strings.TrimSpace(trimmed[n:]) == ""
}

func parseHeading(trimmed string) (level int, text string, ok bool) {
	for level < len(trimmed) && level < 6 && trimmed[level] == '#' {
		level++
	}
	if level == 0 || level >= len(trimmed) || trimmed[level] != ' ' {
		return 0, "", false
	}
	text = strings.TrimSpace(trimmed[level+1:])
	if text != "" && text[len(text)-1] == '#' {
		end := len(text)
		for end > 0 && text[end-1] == '#' {
			end--
		}
		if end == 0 {
			text = ""
		} else if text[end-1] == ' ' || text[end-1] == '\t' {
			text = strings.TrimSpace(text[:end])
		}
	}
	return level, text, true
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

type listMarkerKind uint8

const (
	listMarkerBullet listMarkerKind = iota
	listMarkerOrdered
	listMarkerTaskOpen
	listMarkerTaskDone
)

func parseListItem(line string) (marker, body string, ok bool) {
	_, marker, body, _, ok = parseListItemFull(line)
	return marker, body, ok
}

func parseListItemFull(line string) (indent int, marker, body string, kind listMarkerKind, ok bool) {
	pos := 0
	for pos < len(line) {
		switch line[pos] {
		case ' ':
			indent++
			pos++
		case '\t':
			indent += 2
			pos++
		default:
			goto doneIndent
		}
	}
doneIndent:
	rest := line[pos:]
	if len(rest) >= 2 && (rest[0] == '-' || rest[0] == '*' || rest[0] == '+') && rest[1] == ' ' {
		body = rest[2:]
		switch {
		case body == "[ ]" || strings.HasPrefix(body, "[ ] "):
			return indent, "☐", strings.TrimPrefix(strings.TrimPrefix(body, "[ ]"), " "), listMarkerTaskOpen, true
		case body == "[x]" || body == "[X]" || strings.HasPrefix(body, "[x] ") || strings.HasPrefix(body, "[X] "):
			return indent, "☑", strings.TrimPrefix(body[3:], " "), listMarkerTaskDone, true
		default:
			return indent, "•", body, listMarkerBullet, true
		}
	}
	j := 0
	for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
		j++
	}
	if j > 0 && j+1 < len(rest) && (rest[j] == '.' || rest[j] == ')') && rest[j+1] == ' ' {
		return indent, rest[:j+1], rest[j+2:], listMarkerOrdered, true
	}
	return 0, "", "", listMarkerBullet, false
}

func looksLikeTableRow(trimmed string) bool {
	return strings.Contains(trimmed, "|")
}

func isTableSeparator(trimmed string) bool {
	if !strings.Contains(trimmed, "|") || !strings.Contains(trimmed, "-") {
		return false
	}
	cells := splitTableCells(trimmed)
	if len(cells) == 0 {
		return false
	}
	for _, cell := range cells {
		if !isSeparatorCell(cell) {
			return false
		}
	}
	return true
}

func isSeparatorCell(cell string) bool {
	if cell == "" {
		return false
	}
	s := strings.TrimPrefix(cell, ":")
	s = strings.TrimSuffix(s, ":")
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '-' {
			return false
		}
	}
	return true
}

func splitTableCells(row string) []string {
	row = strings.TrimSpace(row)
	var cells []string
	start := 0
	for i := 0; i < len(row); {
		switch row[i] {
		case '`':
			if _, adv, ok := findCodeSpan(row[i:]); ok {
				i += adv
				continue
			}
			for i < len(row) && row[i] == '`' {
				i++
			}
			continue
		case '\\':
			if i+1 < len(row) && isASCIIPunct(row[i+1]) {
				i += 2
				continue
			}
		case '|':
			cells = append(cells, row[start:i])
			i++
			start = i
			continue
		}
		i++
	}
	cells = append(cells, row[start:])
	if len(cells) > 1 && strings.TrimSpace(cells[0]) == "" {
		cells = cells[1:]
	}
	if len(cells) > 1 && strings.TrimSpace(cells[len(cells)-1]) == "" {
		cells = cells[:len(cells)-1]
	}
	for i, c := range cells {
		cells[i] = unescapeTablePipes(strings.TrimSpace(c))
	}
	return cells
}

func unescapeTablePipes(s string) string {
	if !strings.Contains(s, `\|`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+1 < len(s) {
			if s[i+1] == '|' {
				b.WriteByte('|')
				i += 2
				continue
			}
			if s[i+1] == '\\' {
				b.WriteString(`\\`)
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}
