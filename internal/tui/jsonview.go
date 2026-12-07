package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// looksJSON reports whether s is a JSON object or array. Scalars such as "1"
// or "true" are shown as plain text.
func looksJSON(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" || (t[0] != '{' && t[0] != '[') {
		return false
	}
	return json.Valid([]byte(t))
}

// jsonView renders a JSON value in one of the popup's views: 'd' is the value
// as stored, 'b' is indented (beautiful) and 'm' is compacted (minify).
func jsonView(s string, mode byte) string {
	var buf bytes.Buffer
	switch mode {
	case 'b':
		if json.Indent(&buf, []byte(s), "", "  ") == nil {
			return buf.String()
		}
	case 'm':
		if json.Compact(&buf, []byte(s)) == nil {
			return buf.String()
		}
	}
	return s
}

// showJSON opens the cell popup for a JSON value. Keys: D = default (as stored),
// B = beautiful (indented), M = minify (one line). Esc closes the popup.
func (u *ui) showJSON(title, body string) {
	tv := tview.NewTextView().SetScrollable(true).SetWrap(true)
	tv.SetBorder(true).SetTitleAlign(tview.AlignLeft)
	names := map[byte]string{'d': "default", 'b': "beautiful", 'm': "minify"}
	show := func(mode byte) {
		tv.SetText(tview.Escape(jsonView(body, mode)))
		tv.SetTitle(fmt.Sprintf("%s| view: %s | D default  B beautiful  M minify | Esc=close ", title, names[mode]))
	}
	tv.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyRune {
			switch ev.Rune() {
			case 'd', 'D':
				show('d')
				return nil
			case 'b', 'B':
				show('b')
				return nil
			case 'm', 'M':
				show('m')
				return nil
			}
		}
		return ev
	})
	show('d')
	u.root.AddPage("text", center(tv, 0.8, 0.7), true, true)
	u.app.SetFocus(tv)
}
