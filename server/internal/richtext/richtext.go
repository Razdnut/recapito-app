// Package richtext turns text written in a sender's own markup (Slack, Discord,
// Markdown, Telegram, HTML) into plain text plus a list of styled ranges.
//
// Nothing here produces markup: clients get characters and offsets, so a
// message can make a word bold and can never add an element or a script. What
// is not recognised stays in the text as it was written.
package richtext

import (
	"html"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"recapito/server/internal/model"
)

// maxStyles bounds what a small message can add to storage. Marks past it are
// still removed from the text.
const maxStyles = 200

// Text is plain text with its styled ranges, in UTF-16 code units.
type Text struct {
	Plain  string
	Styles []model.TextStyle
}

// Plain is text without any styles.
func Plain(s string) Text { return Text{Plain: s} }

func units(s string) int {
	n := 0
	for _, r := range s {
		if n++; r > 0xFFFF {
			n++
		}
	}
	return n
}

// Join concatenates parts with sep between them.
func Join(parts []Text, sep string) Text {
	var b strings.Builder
	var out Text
	at, gap := 0, units(sep)
	for i, p := range parts {
		if i > 0 {
			b.WriteString(sep)
			at += gap
		}
		b.WriteString(p.Plain)
		for _, s := range p.Styles {
			if len(out.Styles) < maxStyles {
				out.Styles = append(out.Styles, model.TextStyle{Style: s.Style, Start: s.Start + at, End: s.End + at})
			}
		}
		at += units(p.Plain)
	}
	out.Plain = b.String()
	return out
}

// Trim removes surrounding white space.
func (t Text) Trim() Text {
	left := strings.TrimLeftFunc(t.Plain, unicode.IsSpace)
	cut := units(t.Plain[:len(t.Plain)-len(left)])
	out := Text{Plain: strings.TrimRightFunc(left, unicode.IsSpace)}
	for _, s := range t.Styles {
		out.Styles = append(out.Styles, model.TextStyle{Style: s.Style, Start: s.Start - cut, End: s.End - cut})
	}
	out.Styles = clip(out.Styles, units(out.Plain))
	return out
}

// Shortened replaces the text with a shorter version of itself, one that keeps
// its beginning, and drops the styles past its end.
func (t Text) Shortened(plain string) Text {
	return Text{Plain: plain, Styles: clip(t.Styles, units(plain))}
}

func clip(in []model.TextStyle, end int) []model.TextStyle {
	var out []model.TextStyle
	for _, s := range in {
		s.Start, s.End = max(s.Start, 0), min(s.End, end)
		if s.Start < s.End {
			out = append(out, s)
		}
	}
	return out
}

// dialect is one flavour of inline marks.
type dialect struct {
	marks map[string][]string
	// anywhere lets a mark start or end inside a word. Otherwise a single
	// character mark must stand at a word's edge, so snake_case and 2*3*4 stay.
	anywhere bool
	// oneLine ends every open mark at the end of its line; otherwise a blank
	// line does.
	oneLine  bool
	escapes  bool // a backslash makes the next punctuation mark literal
	links    bool // [label](address)
	headings bool // "# Heading" lines
	slack    bool // <address|label> and Slack's three entities
}

var (
	bold      = []string{model.StyleBold}
	italic    = []string{model.StyleItalic}
	underline = []string{model.StyleUnderline}
	strike    = []string{model.StyleStrike}
	both      = []string{model.StyleBold, model.StyleItalic}

	// Slack's bold is a single asterisk. The double one is what Grafana and
	// Mattermost senders put in the same payload.
	slackDialect = dialect{oneLine: true, slack: true,
		marks: map[string][]string{"*": bold, "**": bold, "_": italic, "~": strike}}
	discordDialect = dialect{escapes: true, links: true, headings: true,
		marks: map[string][]string{"*": italic, "**": bold, "***": both, "_": italic, "__": underline, "~~": strike}}
	markdownDialect = dialect{escapes: true, links: true, headings: true,
		marks: map[string][]string{"*": italic, "**": bold, "***": both, "_": italic, "__": bold, "___": both, "~~": strike}}
	telegramDialect = dialect{escapes: true, links: true, anywhere: true,
		marks: map[string][]string{"*": bold, "_": italic, "__": underline, "~": strike}}
	telegramOldDialect = dialect{escapes: true, links: true, anywhere: true,
		marks: map[string][]string{"*": bold, "_": italic}}
)

// Slack reads Slack's mrkdwn.
func Slack(s string) Text { return slackDialect.parse(s) }

// SlackPlain reads a Slack text that takes no marks, which still escapes &, < and >.
func SlackPlain(s string) Text { return Plain(slackEntities.Replace(s)) }

// Discord reads Discord's Markdown.
func Discord(s string) Text { return discordDialect.parse(s) }

// Markdown reads the inline part of ordinary Markdown.
func Markdown(s string) Text { return markdownDialect.parse(s) }

// TelegramMarkdown reads Telegram's MarkdownV2, or its older Markdown.
func TelegramMarkdown(s string, v2 bool) Text {
	if v2 {
		return telegramDialect.parse(s)
	}
	return telegramOldDialect.parse(s)
}

var slackEntities = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")

const (
	maxLabel = 1000
	maxURL   = 2048
)

// edit replaces a stretch of the source; edits never overlap and are added in order
// except for marks, which are only known once their pair is found.
type edit struct {
	start, end int
	with       string
}

type rawStyle struct {
	style      string
	start, end int
}

func (d dialect) parse(s string) Text {
	var edits []edit
	var styles []rawStyle
	open := map[string]int{} // mark → where it starts, at most one of each
	noFence, noTick := false, false

	lineStart, heading := true, -1
	endHeading := func(at int) {
		if heading >= 0 {
			styles = append(styles, rawStyle{model.StyleBold, heading, at})
			heading = -1
		}
	}
	for i := 0; i < len(s); {
		if lineStart {
			lineStart = false
			if n := headingMark(s[i:]); d.headings && n > 0 {
				edits = append(edits, edit{start: i, end: i + n})
				i += n
				heading = i
				continue
			}
		}
		c := s[i]
		switch {
		case c == '\n':
			endHeading(i)
			lineStart = true
			if d.oneLine || i+1 < len(s) && s[i+1] == '\n' {
				clear(open)
			}
			i++
			continue

		case c == '\\' && d.escapes && i+1 < len(s) && isPunct(s[i+1]):
			edits = append(edits, edit{start: i, end: i + 1})
			i += 2
			continue

		case c == '`':
			if strings.HasPrefix(s[i:], "```") && !noFence {
				if n := strings.Index(s[i+3:], "```"); n > 0 {
					from, to := i+3, i+3+n
					from += fenceHead(s[from:to], !d.slack)
					inner := to
					if inner > from && s[inner-1] == '\n' {
						inner--
					}
					edits = append(edits, edit{start: i, end: from})
					if d.slack {
						edits = append(edits, slackEntityEdits(s, from, inner)...)
					}
					edits = append(edits, edit{start: inner, end: to + 3})
					styles = append(styles, rawStyle{model.StyleCode, from, inner})
					i = to + 3
					continue
				} else if n < 0 {
					noFence = true
				}
			}
			run := runLen(s[i:], '`')
			if run == 1 && !noTick {
				line := s[i+1:]
				n := strings.IndexByte(line, '`')
				noTick = n < 0
				if n > 0 && strings.IndexByte(line[:n], '\n') < 0 {
					edits = append(edits, edit{start: i, end: i + 1})
					if d.slack {
						edits = append(edits, slackEntityEdits(s, i+1, i+1+n)...)
					}
					edits = append(edits, edit{start: i + 1 + n, end: i + 2 + n})
					styles = append(styles, rawStyle{model.StyleCode, i + 1, i + 1 + n})
					i += n + 2
					continue
				}
			}
			i += run
			continue

		case c == '[' && d.links:
			if label, address, n := markdownLink(s[i:]); n > 0 {
				if d.escapes {
					label = unescape(label)
				}
				edits = append(edits, edit{start: i, end: i + n, with: linkText(label, address)})
				i += n
				continue
			}

		case c == '<' && d.slack:
			if with, n := slackAngle(s[i:]); n > 0 {
				edits = append(edits, edit{start: i, end: i + n, with: with})
				i += n
				continue
			}

		case c == '&' && d.slack:
			if n, with := slackEntity(s[i:]); n > 0 {
				edits = append(edits, edit{start: i, end: i + n, with: with})
				i += n
				continue
			}

		case c == 'h':
			// Marks inside an address belong to it.
			if n := bareURL(s[i:]); n > 0 {
				i += n
				continue
			}

		case strings.IndexByte("*_~", c) >= 0:
			n := runLen(s[i:], c)
			mark := s[i : i+n]
			_, known := d.marks[mark]
			prev, _ := utf8.DecodeLastRuneInString(s[:i])
			next, _ := utf8.DecodeRuneInString(s[i+n:])
			atStart, atEnd := i == 0, i+n == len(s)
			inWord := !d.anywhere && n == 1
			closes := !unicode.IsSpace(prev) && !(inWord && !atEnd && isWord(next))
			pair := func(mark string, from, to int) {
				w := len(mark)
				edits = append(edits, edit{start: from, end: from + w}, edit{start: to, end: to + w})
				for _, name := range d.marks[mark] {
					styles = append(styles, rawStyle{name, from + w, to})
				}
				// A pair closes over whatever was opened inside it.
				for m, at := range open {
					if at >= from {
						delete(open, m)
					}
				}
			}
			one, two, three := strings.Repeat(string(c), 1), strings.Repeat(string(c), 2), strings.Repeat(string(c), 3)
			from, isOpen := open[mark]
			at1, open1 := open[one]
			at2, open2 := open[two]
			at3, open3 := open[three]
			switch {
			case closes && isOpen:
				pair(mark, from, i)
			case closes && n == 3 && open1 && open2:
				// "**a *b***" ends both, the inner one first.
				if at1 > at2 {
					pair(one, at1, i)
					pair(two, at2, i+1)
				} else {
					pair(two, at2, i)
					pair(one, at1, i+2)
				}
			case closes && n < 3 && open3:
				// "***a* b**" opened both; the part next to the text ends first.
				delete(open, three)
				pair(mark, at3+3-n, i)
				open[three[n:]] = at3
			case known && !atEnd && !unicode.IsSpace(next) && !(inWord && !atStart && isWord(prev)):
				open[mark] = i
			}
			i += n
			continue
		}
		i++
	}
	endHeading(len(s))
	return render(s, edits, styles)
}

// render applies edits and moves the styles to where their text ended up.
func render(s string, edits []edit, styles []rawStyle) Text {
	if len(edits) == 0 && len(styles) == 0 {
		return Plain(s)
	}
	slices.SortStableFunc(edits, func(a, b edit) int { return a.start - b.start })
	slices.SortStableFunc(styles, func(a, b rawStyle) int { return a.start - b.start })
	if len(styles) > maxStyles {
		styles = styles[:maxStyles]
	}
	// Only the ends of the styles need translating.
	want := make([]int, 0, 2*len(styles))
	for _, st := range styles {
		want = append(want, st.start, st.end)
	}
	slices.Sort(want)
	want = slices.Compact(want)
	at := make(map[int]int, len(want))

	var b strings.Builder
	out := 0 // UTF-16 units written
	copyTo := func(from, to int) {
		for len(want) > 0 && want[0] <= to {
			w := max(want[0], from)
			b.WriteString(s[from:w])
			out += units(s[from:w])
			at[want[0]] = out
			from, want = w, want[1:]
		}
		b.WriteString(s[from:to])
		out += units(s[from:to])
	}
	pos := 0
	for _, e := range edits {
		copyTo(pos, e.start)
		b.WriteString(e.with)
		out += units(e.with)
		pos = e.end
	}
	copyTo(pos, len(s))

	t := Text{Plain: b.String()}
	if strings.TrimSpace(t.Plain) == "" {
		return Plain(s) // nothing but marks: better odd than an empty alert
	}
	for _, st := range styles {
		if from, to := at[st.start], at[st.end]; from < to {
			t.Styles = append(t.Styles, model.TextStyle{Style: st.style, Start: from, End: to})
		}
	}
	return t
}

func runLen(s string, c byte) int {
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	return n
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func isPunct(c byte) bool {
	return c > ' ' && c < 0x7f && !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z')
}

// headingMark is the length of "# " to "###### " at the start of a line.
func headingMark(s string) int {
	n := runLen(s, '#')
	if n == 0 || n > 6 || n >= len(s) || s[n] != ' ' {
		return 0
	}
	return n + 1
}

// fenceHead is what a code block drops before its first line: the line break
// after the fence, with the language name when the dialect has one.
func fenceHead(s string, language bool) int {
	n := strings.IndexByte(s, '\n')
	if n < 0 || n == len(s)-1 || n > 0 && (!language || strings.ContainsAny(s[:n], " \t")) {
		return 0
	}
	return n + 1
}

// bareURL is the length of the http address s starts with, or 0.
func bareURL(s string) int {
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		return 0
	}
	n := strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("<>|)]`\"", r) })
	if n < 0 {
		n = len(s)
	}
	return len(strings.TrimRight(s[:n], "*_~.,;:!?"))
}

func isHTTP(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

// linkText shows a link's address next to its label, so a label can never
// hide where a link goes.
func linkText(label, address string) string {
	if label = strings.TrimSpace(label); label == "" || label == address {
		return address
	}
	return label + " (" + address + ")"
}

// markdownLink reads [label](address) at the start of s. Only http and https
// addresses count; anything else stays as written.
func markdownLink(s string) (label, address string, n int) {
	mid := strings.Index(s[:min(len(s), maxLabel)], "](")
	if mid < 0 || strings.ContainsAny(s[1:mid], "[\n") {
		return "", "", 0
	}
	rest := s[mid+2:]
	end := strings.IndexByte(rest[:min(len(rest), maxURL)], ')')
	if end < 0 || !isHTTP(rest[:end]) || strings.ContainsAny(rest[:end], " \t\n") {
		return "", "", 0
	}
	return s[1:mid], rest[:end], mid + 2 + end + 1
}

func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && isPunct(s[i+1]) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// slackAngle reads <...> at the start of s: a link, a mention or a date.
func slackAngle(s string) (with string, n int) {
	end := strings.IndexByte(s[:min(len(s), maxURL+maxLabel)], '>')
	if end < 2 || strings.ContainsAny(s[1:end], "<\n") {
		return "", 0
	}
	target, label, _ := strings.Cut(slackEntities.Replace(s[1:end]), "|")
	switch {
	case target == "":
	case isHTTP(target):
		return linkText(label, target), end + 1
	case strings.HasPrefix(target, "mailto:"), strings.HasPrefix(target, "tel:"):
		_, address, _ := strings.Cut(target, ":")
		return linkText(label, address), end + 1
	case target[0] == '@' || target[0] == '#':
		if label != "" {
			return target[:1] + strings.TrimLeft(label, "@#"), end + 1
		}
		return target, end + 1
	case target[0] == '!':
		if label != "" {
			return label, end + 1
		}
		if word := target[1:]; word == "here" || word == "channel" || word == "everyone" {
			return "@" + word, end + 1
		}
	}
	return "", 0
}

func slackEntity(s string) (n int, with string) {
	switch {
	case strings.HasPrefix(s, "&lt;"):
		return 4, "<"
	case strings.HasPrefix(s, "&gt;"):
		return 4, ">"
	case strings.HasPrefix(s, "&amp;"):
		return 5, "&"
	}
	return 0, ""
}

func slackEntityEdits(s string, from, to int) []edit {
	var out []edit
	for i := from; i < to; i++ {
		if n, with := slackEntity(s[i:to]); n > 0 {
			out = append(out, edit{start: i, end: i + n, with: with})
			i += n - 1
		}
	}
	return out
}

var tagStyles = map[string]string{
	"b": model.StyleBold, "strong": model.StyleBold, "i": model.StyleItalic, "em": model.StyleItalic,
	"u": model.StyleUnderline, "ins": model.StyleUnderline,
	"s": model.StyleStrike, "strike": model.StyleStrike, "del": model.StyleStrike,
	"code": model.StyleCode, "pre": model.StyleCode,
}

// pageStyles adds the tags that only a whole HTML page uses.
var pageStyles = map[string]string{
	"h1": model.StyleBold, "h2": model.StyleBold, "h3": model.StyleBold,
	"h4": model.StyleBold, "h5": model.StyleBold, "h6": model.StyleBold, "th": model.StyleBold,
	"tt": model.StyleCode, "kbd": model.StyleCode, "samp": model.StyleCode,
}

var telegramOther = map[string]bool{"a": true, "blockquote": true, "tg-spoiler": true, "tg-emoji": true, "span": true}

var blockTags = map[string]bool{
	"br": true, "p": true, "div": true, "li": true, "ul": true, "ol": true, "tr": true, "table": true, "blockquote": true, "pre": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "hr": true, "section": true, "article": true, "header": true, "footer": true,
}

var hiddenTags = map[string]bool{"script": true, "style": true, "head": true, "title": true, "template": true}

// TelegramHTML reads the tags Telegram knows and leaves any other as written.
// link is the first link's address, which the text does not repeat.
func TelegramHTML(s string) (t Text, link string) { return parseHTML(s, false) }

// HTML reads a page or a fragment: line breaks follow its blocks and tags it
// does not know are dropped.
func HTML(s string) (t Text, link string) { return parseHTML(s, true) }

type openTag struct {
	name, style string
	start       int
}

func parseHTML(s string, page bool) (Text, string) {
	source := s
	var b strings.Builder
	var t Text
	var link, address string
	var open []openTag
	at, linkAt, pre := 0, 0, 0

	put := func(x string) { b.WriteString(x); at += units(x) }
	endsWith := func(suffixes ...string) bool {
		if b.Len() == 0 {
			return true
		}
		for _, x := range suffixes {
			if strings.HasSuffix(b.String(), x) {
				return true
			}
		}
		return false
	}
	text := func(x string) {
		if x == "" {
			return
		}
		x = html.UnescapeString(x)
		if page && pre == 0 {
			// White space in a page's source is only a separator.
			lead := unicode.IsSpace(firstRune(x))
			trail := unicode.IsSpace(lastRune(x))
			x = strings.Join(strings.Fields(x), " ")
			if lead && !endsWith(" ", "\n") {
				put(" ")
			}
			if x != "" && trail {
				x += " "
			}
		}
		put(x)
	}
	for len(s) > 0 {
		lt := strings.IndexByte(s, '<')
		if lt < 0 {
			text(s)
			break
		}
		if page && strings.HasPrefix(s[lt:], "<!") {
			text(s[:lt])
			closing := ">"
			if strings.HasPrefix(s[lt:], "<!--") {
				closing = "-->"
			}
			n := strings.Index(s[lt:], closing)
			if n < 0 {
				break
			}
			s = s[lt+n+len(closing):]
			continue
		}
		name, attrs, end, n := readTag(s[lt:])
		style := tagStyles[name]
		if style == "" && page {
			style = pageStyles[name]
		}
		if n == 0 || !page && style == "" && !telegramOther[name] {
			// Not a tag of ours: the sign itself is text.
			text(s[:lt] + "&lt;")
			s = s[lt+1:]
			continue
		}
		text(s[:lt])
		s = s[lt+n:]
		if page && !end && hiddenTags[name] {
			m := indexFold(s, "</"+name)
			if m < 0 {
				break
			}
			s = s[m:]
			continue
		}
		if name == "pre" {
			if end {
				pre = max(pre-1, 0)
			} else {
				pre++
			}
		}
		if page && end && blockTags[name] {
			// Close the style before the break, so it covers only the words.
			open, t.Styles = closeTag(open, t.Styles, name, at)
		}
		if page && blockTags[name] && (name == "br" || !endsWith("\n")) {
			put("\n")
		}
		if page && !end {
			switch name {
			case "li":
				put("• ")
			case "td", "th":
				if !endsWith(" ", "\n") {
					put(" ")
				}
			}
		}
		switch {
		case name == "a" && !end:
			address, linkAt = href(attrs), b.Len()
		case name == "a" && address != "":
			shown := strings.TrimSpace(b.String()[linkAt:])
			if link == "" {
				link = address
			} else if shown != address && address != link {
				put(" (" + address + ")")
			}
			address = ""
		case style != "" && !end:
			open = append(open, openTag{name, style, at})
		case style != "":
			open, t.Styles = closeTag(open, t.Styles, name, at)
		}
	}
	if t.Plain = b.String(); strings.TrimSpace(t.Plain) == "" {
		return Plain(source), ""
	}
	return t, link
}

// closeTag ends the innermost open tag called name.
func closeTag(open []openTag, styles []model.TextStyle, name string, at int) ([]openTag, []model.TextStyle) {
	for i := len(open) - 1; i >= 0 && i >= len(open)-32; i-- {
		if open[i].name != name {
			continue
		}
		if open[i].start < at && len(styles) < maxStyles {
			styles = append(styles, model.TextStyle{Style: open[i].style, Start: open[i].start, End: at})
		}
		return slices.Delete(open, i, i+1), styles
	}
	return open, styles
}

// readTag reads the tag s starts with. n is its length, 0 when it is not one.
func readTag(s string) (name, attrs string, end bool, n int) {
	n = strings.IndexByte(s[:min(len(s), 2*maxURL)], '>')
	if n < 2 || strings.IndexByte(s[1:n], '<') >= 0 {
		return "", "", false, 0
	}
	body := s[1:n]
	if end = body[0] == '/'; end {
		body = body[1:]
	}
	i := 0
	for i < len(body) && (body[i] == '-' || body[i] >= '0' && body[i] <= '9' || body[i]|0x20 >= 'a' && body[i]|0x20 <= 'z') {
		i++
	}
	if i == 0 || body[0] == '-' || body[0] >= '0' && body[0] <= '9' || i < len(body) && !strings.ContainsRune(" \t\r\n/", rune(body[i])) {
		return "", "", false, 0
	}
	return strings.ToLower(body[:i]), body[i:], end, n + 1
}

// href returns the http address in a tag's attributes, or "".
func href(attrs string) string {
	i := indexFold(attrs, "href=")
	if i < 1 || !unicode.IsSpace(rune(attrs[i-1])) {
		return ""
	}
	v := attrs[i+len("href="):]
	if v != "" && (v[0] == '"' || v[0] == '\'') {
		end := strings.IndexByte(v[1:], v[0])
		if end < 0 {
			return ""
		}
		v = v[1 : 1+end]
	} else if f := strings.Fields(v); len(f) > 0 {
		v = f[0]
	}
	if v = strings.TrimSpace(html.UnescapeString(v)); !isHTTP(v) || strings.ContainsAny(v, " \t\n") {
		return ""
	}
	return v
}

// indexFold finds an ASCII needle ignoring case.
func indexFold(s, needle string) int {
	for i := 0; i+len(needle) <= len(s); i++ {
		if strings.EqualFold(s[i:i+len(needle)], needle) {
			return i
		}
	}
	return -1
}

func firstRune(s string) rune { r, _ := utf8.DecodeRuneInString(s); return r }
func lastRune(s string) rune  { r, _ := utf8.DecodeLastRuneInString(s); return r }
