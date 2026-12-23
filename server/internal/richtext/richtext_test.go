package richtext

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// show writes styled text as {style:words}, so a test reads like the result.
func show(t *testing.T, x Text) string {
	t.Helper()
	u := utf16.Encode([]rune(x.Plain))
	out := x.Plain
	for _, s := range x.Styles {
		if s.Start < 0 || s.Start >= s.End || s.End > len(u) {
			t.Fatalf("style %+v is outside %q", s, x.Plain)
		}
		out += fmt.Sprintf(" {%s:%s}", s.Style, string(utf16.Decode(u[s.Start:s.End])))
	}
	return out
}

func TestDialects(t *testing.T) {
	v2 := func(s string) Text { return TelegramMarkdown(s, true) }
	page := func(s string) Text { x, _ := HTML(s); return x.Trim() }
	tg := func(s string) Text { x, _ := TelegramHTML(s); return x }
	for _, c := range []struct {
		name  string
		parse func(string) Text
		in    string
		want  string
	}{
		{"komodo", Slack, "server: *Prox_ubuntu*\nimage: *ghcr.io/razdnut/recapito-app:latest*", "server: Prox_ubuntu\nimage: ghcr.io/razdnut/recapito-app:latest {bold:Prox_ubuntu} {bold:ghcr.io/razdnut/recapito-app:latest}"},
		{"komodo percent", Slack, "*server-hpwx0* (Home) cpu usage at *11.4%*", "server-hpwx0 (Home) cpu usage at 11.4% {bold:server-hpwx0} {bold:11.4%}"},
		{"slack all", Slack, "*b* _i_ ~s~ `c` *_both_*", "b i s c both {bold:b} {italic:i} {strike:s} {code:c} {bold:both} {italic:both}"},
		{"grafana in slack", Slack, "**Firing**\nValue", "Firing\nValue {bold:Firing}"},
		{"emoji offsets", Slack, "🔴🔴 *giù* ✅", "🔴🔴 giù ✅ {bold:giù}"},
		{"slack link", Slack, "see <https://e.com/a?x=1&amp;y=2|the log> and <https://e.com>", "see the log (https://e.com/a?x=1&y=2) and https://e.com"},
		{"slack bold link", Slack, "*<https://e.com|log>*", "log (https://e.com) {bold:log (https://e.com)}"},
		{"slack script link", Slack, "<javascript:alert(1)|x>", "<javascript:alert(1)|x>"},
		{"slack empty link", Slack, "a <|> b", "a <|> b"},
		{"slack mentions", Slack, "<!here> <#C1|ops> <@U1> 1 &lt; 2", "@here #ops @U1 1 < 2"},
		{"slack code", Slack, "```\na *b* &gt; c\n```", "a *b* > c {code:a *b* > c}"},
		{"slack line ends mark", Slack, "*a\nb*", "*a\nb*"},
		{"globs", Slack, "rm *.log *.tmp", "rm *.log *.tmp"},
		{"sums", Slack, "2 * 3 * 4 and 2*3*4", "2 * 3 * 4 and 2*3*4"},
		{"snake", Slack, "my_var_name and _x_", "my_var_name and x {italic:x}"},
		{"address", Slack, "https://e.com/_a_/*b* *c*", "https://e.com/_a_/*b* c {bold:c}"},
		{"bold address", Slack, "*https://e.com/a_b*", "https://e.com/a_b {bold:https://e.com/a_b}"},
		{"late opener wins", Slack, "*.log *a*", "*.log a {bold:a}"},

		{"discord", Discord, "**b** *i* _i_ __u__ ~~s~~ ***x***", "b i i u s x {bold:b} {italic:i} {italic:i} {underline:u} {strike:s} {bold:x} {italic:x}"},
		{"discord heading", Discord, "# Up\n#tag", "Up\n#tag {bold:Up}"},
		{"discord fence", Discord, "log:\n```go\nx := 1\n```\nend", "log:\nx := 1\nend {code:x := 1}"},
		{"discord escape", Discord, `\*no\* **a\*b**`, "*no* a*b {bold:a*b}"},
		{"only marks", Discord, "# ", "# "},

		{"markdown", Markdown, "**b** __b__ *i* [log](https://e.com/x_y_z)", "b b i log (https://e.com/x_y_z) {bold:b} {bold:b} {italic:i}"},
		{"nested, one end", Markdown, "**bold *italic***", "bold italic {bold:bold italic} {italic:italic}"},
		{"nested, one end, reversed", Discord, "*italic **bold***", "italic bold {italic:italic bold} {bold:bold}"},
		{"nested, one start", Markdown, "***a* b**", "a b {bold:a b} {italic:a}"},
		{"nested, one start, reversed", Markdown, "***a** b*", "a b {italic:a b} {bold:a}"},
		{"markdown script link", Markdown, "[x](javascript:alert(1))", "[x](javascript:alert(1))"},
		{"markdown list", Markdown, "* one\n* two", "* one\n* two"},
		{"blank line ends mark", Markdown, "**a\n\nb**", "**a\n\nb**"},
		{"across a line", Markdown, "**a\nb**", "a\nb {bold:a\nb}"},

		{"telegram v2", v2, `*b* _i_ __u__ ~s~ v1\.2`, "b i u s v1.2 {bold:b} {italic:i} {underline:u} {strike:s}"},
		{"telegram in word", v2, "a*b*c", "abc {bold:b}"},
		{"telegram html", tg, `<b>Down</b> <i>x</i> 2<3 <foo> &lt;b&gt;`, "Down x 2<3 <foo> <b> {bold:Down} {italic:x}"},
		{"telegram links", tg, `<a href="https://e.com/1">one</a> <a href='https://e.com/2'>two</a>`, "one two (https://e.com/2)"},

		{"page", page, "<html><head><title>T</title><style>b{}</style></head><body><h1>Hi</h1>\n<p>a  <b>b</b></p><ul><li>x</li><li>y</li></ul><script>alert(1)</script></body></html>", "Hi\na b\n• x\n• y {bold:Hi} {bold:b}"},
		{"page image only", page, `<img src="x" onerror="alert(1)">`, `<img src="x" onerror="alert(1)">`},
	} {
		if got := show(t, c.parse(c.in)); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestJoinTrimShorten(t *testing.T) {
	x := Join([]Text{Plain("  🔴"), Slack("*a* b"), Slack("_c_")}, "\n").Trim()
	if got := show(t, x); got != "🔴\na b\nc {bold:a} {italic:c}" {
		t.Errorf("got %q", got)
	}
	if got := show(t, x.Shortened("🔴\na…")); got != "🔴\na… {bold:a}" {
		t.Errorf("shortened %q", got)
	}
}

// A small message must not cost much time or storage, whatever it holds.
func TestHostileInputIsBounded(t *testing.T) {
	parsers := map[string]func(string) Text{
		"slack": Slack, "discord": Discord, "markdown": Markdown,
		"telegram": func(s string) Text { return TelegramMarkdown(s, true) },
		"html":     func(s string) Text { x, _ := HTML(s); return x },
		"tghtml":   func(s string) Text { x, _ := TelegramHTML(s); return x },
	}
	for name, parse := range parsers {
		for _, unit := range []string{"*a ", "*a* ", "[", "[a](", "<", "<a", "`", "` ", "```", "``` ", "\\", "&", "&lt;", "_*~`", "***a* ", "**a *b*** ", "<b>", "<b></i>", "<b>x</b>", "<!--", "<script>", "<script></script>", "<a href=https://e.com/>x</a>", "http://", "# a\n", "🔴*a*"} {
			in := strings.Repeat(unit, 1<<16/len(unit))
			start := time.Now()
			x := parse(in)
			if d := time.Since(start); d > 2*time.Second {
				t.Errorf("%s %q took %v", name, unit, d)
			}
			if len(x.Styles) > maxStyles {
				t.Errorf("%s %q: %d styles", name, unit, len(x.Styles))
			}
			show(t, x)
		}
	}
}

func FuzzDialects(f *testing.F) {
	f.Add("*a* _b_ `c` <https://e.com|x> [a](https://e.com) <b>x</b>\n# h\n```go\nx\n```")
	f.Fuzz(func(t *testing.T, s string) {
		s = strings.ToValidUTF8(s, "?")
		show(t, Slack(s))
		show(t, Discord(s).Trim())
		show(t, Markdown(s))
		show(t, TelegramMarkdown(s, true))
		h, _ := HTML(s)
		show(t, h.Trim())
		h, _ = TelegramHTML(s)
		show(t, Join([]Text{h, Slack(s)}, "\n"))
	})
}
