package terminal

import (
	"fmt"
	"os"
	"strings"
	"unicode"

	"golang.org/x/term"
)

// rgb is a color from Scanii's palette, with the closest of the 256 colors for
// terminals that cannot show it.
type rgb struct {
	r, g, b uint8
	ansi256 uint8
}

// The palette. These are only ever a label or a progress bar, where both the
// text and its background are ours. Plain text keeps the terminal's own color,
// the only one sure to be readable on its background.
var (
	ink       = rgb{0x27, 0x23, 0x43, 236}
	yellow    = rgb{0xff, 0xd8, 0x03, 220}
	gray      = rgb{0x6c, 0x70, 0x80, 243}
	red600    = rgb{0xe7, 0x00, 0x0b, 160}
	lightBlue = rgb{0xba, 0xe8, 0xe8, 152}
	white     = rgb{0xff, 0xff, 0xff, 231}
)

// Label is a word on a colored background that leads a line.
type Label struct {
	text   string
	fg, bg rgb
}

// The labels sc uses.
var (
	LabelFindings   = Label{"FINDINGS", white, red600}
	LabelNoFindings = Label{"NO FINDINGS", ink, lightBlue}
	LabelFailed     = Label{"FAILED", white, gray}

	labelSC = Label{"sc", ink, yellow}
)

// trueColor reports whether the terminal says it shows 24-bit color. Those that
// do not say so get the 256 colors, which every terminal in use has.
func trueColor() bool {
	switch strings.ToLower(os.Getenv("COLORTERM")) {
	case "truecolor", "24bit":
		return true
	}
	// Windows Terminal shows 24-bit color and does not set COLORTERM
	return os.Getenv("WT_SESSION") != "" || strings.HasSuffix(os.Getenv("TERM"), "-direct")
}

// code is the escape sequence that selects the color, for text or background.
func (c rgb) code(background bool) string {
	layer := 38
	if background {
		layer = 48
	}
	if trueColor() {
		return fmt.Sprintf("\033[%d;2;%d;%d;%dm", layer, c.r, c.g, c.b)
	}
	return fmt.Sprintf("\033[%d;5;%dm", layer, c.ansi256)
}

func (l Label) String() string {
	if !IsTTY() {
		return l.text
	}
	return l.bg.code(true) + l.fg.code(false) + Bold + " " + l.text + " " + Reset
}

// Strong marks names and commands.
func Strong(s string) string { return styled(Bold, s) }

// Faint marks details.
func Faint(s string) string { return styled(Dim, s) }

// Bar draws a bar of width cells with done of total filled.
func Bar(done, total float64, width int) string {
	filled := 0
	if total > 0 {
		filled = min(max(int(done/total*float64(width)), 0), width)
	}
	return styled(yellow.code(false), strings.Repeat(string(blockFilled), filled)) +
		styled(gray.code(false), strings.Repeat(string(blockFilled), width-filled))
}

// Clean makes text that sc did not write, such as a file name or an API message,
// safe to print: it could hold escape sequences that move the cursor and fake a
// result, or bidirectional overrides that disguise an extension.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if isUnsafe(r) {
			return '?'
		}
		return r
	}, s)
}

func isUnsafe(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

// Message is an error meant to be read by a person: what went wrong, and what to
// do next with the commands to run in bold.
type Message struct {
	parts []messagePart
	// more are the lines under the first one
	more []messageLine
}

type messageLine struct {
	indent int
	*Message
}

type messagePart struct {
	text  string
	style func(string) string
}

// Command is a command, or part of one, inside a Message.
type Command string

// Detail is a part of a Message that is only there to quote to support.
type Detail string

// NewMessage builds an error out of text and Command parts, joined as they are.
func NewMessage(parts ...any) *Message {
	m := &Message{}
	for _, p := range parts {
		part := messagePart{text: Clean(fmt.Sprint(p))}
		switch p.(type) {
		case Command:
			part.style = Strong
		case Detail:
			part.style = Faint
		}
		m.parts = append(m.parts, part)
	}
	return m
}

// Line adds a line under the message, or a blank one without parts.
func (m *Message) Line(indent int, parts ...any) *Message {
	m.more = append(m.more, messageLine{indent, NewMessage(parts...)})
	return m
}

// Error returns the message as plain text.
func (m *Message) Error() string {
	var sb strings.Builder
	for _, p := range m.parts {
		sb.WriteString(p.text)
	}
	for _, l := range m.more {
		sb.WriteByte('\n')
		if len(l.parts) > 0 {
			sb.WriteString(strings.Repeat(" ", l.indent))
		}
		sb.WriteString(l.Error())
	}
	return sb.String()
}

// wrap lays the first line of the message out in lines of at most width characters, never breaking
// a command, which is there to be copied.
func (m *Message) wrap(width int) []string {
	// a word is what no line break may split: it can mix text and commands, as in
	// "sc ping" followed by a period
	type word struct {
		styled string
		length int
	}
	var words []word
	glue := false
	add := func(text, styledText string) {
		n := len([]rune(text))
		if glue && len(words) > 0 {
			last := &words[len(words)-1]
			last.styled += styledText
			last.length += n
		} else {
			words = append(words, word{styledText, n})
		}
		glue = true
	}
	for _, p := range m.parts {
		if p.style != nil {
			add(p.text, p.style(p.text))
			continue
		}
		for i, w := range strings.Split(p.text, " ") {
			if i > 0 {
				glue = false
			}
			if w != "" {
				add(w, w)
			}
		}
	}

	var lines []string
	var line strings.Builder
	length := 0
	for _, w := range words {
		if length > 0 && length+1+w.length > width {
			lines = append(lines, line.String())
			line.Reset()
			length = 0
		}
		if length > 0 {
			line.WriteByte(' ')
			length++
		}
		line.WriteString(w.styled)
		length += w.length
	}
	return append(lines, line.String())
}

// isTerminal reports whether w is a terminal that may be sent escape sequences.
func isTerminal(w any) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd())) &&
		os.Getenv("NO_COLOR") == "" &&
		os.Getenv("TERM") != "dumb"
}
