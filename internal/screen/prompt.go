package screen

import (
	"regexp"
	"strings"
)

// Option is one choice of a menu.
type Option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// Prompt is a question a CLI shows on its screen.
type Prompt struct {
	// Title is the question, as the screen states it.
	Title string `json:"title"`
	// Lines is the text around it worth reading (codes, explanations).
	Lines []string `json:"lines"`
	// Options are the menu choices; Selected is the one the cursor is on.
	Options  []Option `json:"options"`
	Selected int      `json:"selected"`
	// Input is true when the screen waits for typed text (a code, a key).
	Input bool `json:"input"`
	// Approval: a running turn asks to do something (set by the caller, not read here).
	Approval bool `json:"approval,omitempty"`
	// Links are web addresses shown (to sign in, for instance).
	Links []string `json:"links"`
}

// Key identifies what a prompt asks, so the same question is not asked twice.
func (p *Prompt) Key() string {
	var b strings.Builder
	b.WriteString(p.Title)
	for _, o := range p.Options {
		b.WriteString("|" + o.Label)
	}
	b.WriteString("|" + strings.Join(p.Lines, "/"))
	if p.Input {
		b.WriteString("|input")
	}
	return b.String()
}

var (
	markers   = []string{"❯", "›", ">"}
	numbered  = regexp.MustCompile(`^(?:[❯›>]\s*)?(\d{1,2})[.)]\s+(\S.*)$`)
	urlRe     = regexp.MustCompile(`https?://[^\s<>"'\x60]+`)
	inputHint = regexp.MustCompile(`(?i)(paste|enter|type|incolla|inserisci)[^\n]{0,40}(code|key|token|codice|chiave)|code here|api key:|> *$`)
	waitHint  = regexp.MustCompile(`(?i)press esc to cancel|esc to cancel|one-time code|sign in|browser`)
	boxOnly   = regexp.MustCompile(`^[\s─━═╌┄│┃╭╮╰╯┌┐└┘├┤▔▁▏▕*.·•█▓▒░▄▀]*$`)
)

func marker(line string) (string, bool) {
	t := strings.TrimSpace(line)
	for _, m := range markers {
		if rest, ok := strings.CutPrefix(t, m); ok && strings.HasPrefix(rest, " ") {
			return strings.TrimSpace(rest), true
		}
	}
	return "", false
}

func indent(line string) int { return len([]rune(line)) - len([]rune(strings.TrimLeft(line, " "))) }

// textCol is where an option's text starts, after any marker.
func textCol(line string) int {
	r := []rune(line)
	i := indent(line)
	if i < len(r) {
		for _, m := range markers {
			if string(r[i]) == m {
				i++
				for i < len(r) && r[i] == ' ' {
					i++
				}
				break
			}
		}
	}
	return i
}

// Find looks for a question on the screen: a menu with a cursor, a field to
// fill, or a screen that waits (a sign-in link and a code). Nil when none.
func Find(s *Screen) *Prompt {
	lines := s.Lines()
	// Empty lists, not null, for the web page.
	p := &Prompt{Links: links(s, lines), Options: []Option{}, Lines: []string{}}
	if p.Links == nil {
		p.Links = []string{}
	}

	// The menu: the last row with a cursor marker and at least one other option.
	sel := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if _, ok := marker(lines[i]); ok {
			sel = i
			break
		}
	}
	first, last := -1, -1
	if sel >= 0 {
		first, last = menu(lines, sel, p)
		if len(p.Options) < 2 {
			p.Options, first, last = []Option{}, -1, -1
		}
	}

	// A field: the last non-empty rows ask to paste or type something.
	bottom := lastText(lines)
	for i := bottom; i >= 0 && i > bottom-3; i-- {
		if inputHint.MatchString(lines[i]) && (first < 0 || i > last) {
			p.Input = true
			break
		}
	}

	if len(p.Options) == 0 && !p.Input {
		// A waiting screen is worth showing only with something to do: a link or a code.
		text := strings.Join(lines, "\n")
		if len(p.Links) == 0 || !waitHint.MatchString(text) {
			return nil
		}
	}

	// The title: the meaningful rows above the menu (or above the bottom).
	top := first
	if top < 0 {
		top = bottom + 1
	}
	var above []string
	for i := top - 1; i >= 0 && len(above) < 12; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" || boxOnly.MatchString(t) {
			if len(above) > 0 && i > 0 && strings.TrimSpace(lines[i-1]) == "" {
				break // two blank rows end the block
			}
			continue
		}
		if _, ok := marker(lines[i]); ok {
			break
		}
		above = append([]string{t}, above...)
	}
	// Greetings are not the question.
	for len(above) > 1 && strings.HasPrefix(above[0], "Welcome to") {
		above = above[1:]
	}
	if len(above) > 0 {
		t := title(above, len(p.Options) > 0)
		p.Title = above[t]
		p.Lines = append(append([]string{}, above[:t]...), above[t+1:]...)
	}
	if len(p.Lines) > 8 {
		p.Lines = p.Lines[len(p.Lines)-8:]
	}
	return p
}

// menu reads the options around the selected row.
func menu(lines []string, sel int, p *Prompt) (int, int) {
	selText, _ := marker(lines[sel])
	if numbered.MatchString(strings.TrimSpace(lines[sel])) {
		// Numbered: the numbered rows aligned with the selected one, no more
		// than three rows apart, each with the indented row under it as description.
		col := digitCol(lines[sel])
		isOpt := func(i int) bool {
			return i >= 0 && i < len(lines) && numbered.MatchString(strings.TrimSpace(lines[i])) && digitCol(lines[i]) == col
		}
		rows := []int{sel}
		for i := sel - 1; i >= 0 && rows[0]-i <= 3; i-- {
			if isOpt(i) {
				rows = append([]int{i}, rows...)
			}
		}
		for i := sel + 1; i < len(lines) && i-rows[len(rows)-1] <= 3; i++ {
			if isOpt(i) {
				rows = append(rows, i)
			}
		}
		hi := rows[len(rows)-1]
		for _, i := range rows {
			m := numbered.FindStringSubmatch(strings.TrimSpace(lines[i]))
			if i == sel {
				p.Selected = len(p.Options)
			}
			o := Option{Label: strings.TrimSpace(m[2])}
			if i+1 < len(lines) && !isOpt(i+1) && strings.TrimSpace(lines[i+1]) != "" && indent(lines[i+1]) > col {
				o.Description = strings.TrimSpace(lines[i+1])
				hi = max(hi, i+1)
			}
			p.Options = append(p.Options, o)
		}
		return rows[0], hi
	}
	// Not numbered: the rows next to the selected one, indented alike (deeper than the marker).
	mi := indent(lines[sel])
	optIndent := -1
	same := func(i int) bool {
		t := strings.TrimSpace(lines[i])
		if t == "" || boxOnly.MatchString(t) {
			return false
		}
		if _, ok := marker(lines[i]); ok {
			return false
		}
		in := indent(lines[i])
		if in <= mi {
			return false
		}
		if optIndent < 0 {
			optIndent = in
		}
		return in == optIndent
	}
	first, last := sel, sel
	for last < len(lines)-1 && same(last+1) {
		last++
	}
	for first > 0 && same(first-1) {
		first--
	}
	for i := first; i <= last; i++ {
		label := strings.TrimSpace(lines[i])
		if i == sel {
			label = selText
			p.Selected = len(p.Options)
		}
		p.Options = append(p.Options, Option{Label: strings.TrimSpace(strings.TrimPrefix(label, "✔"))})
	}
	return first, last
}

func lastText(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			return i
		}
	}
	return -1
}

// links gathers web addresses: hyperlinks, and addresses written on the
// screen, joined across rows when a long one wraps.
func links(s *Screen, lines []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(u string) {
		u = strings.TrimRight(u, ".,);:")
		if !seen[u] && (strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://localhost") || strings.HasPrefix(u, "http://127.0.0.1")) {
			seen[u] = true
			out = append(out, u)
		}
	}
	text := strings.Join(lines, "\n")
	for _, l := range s.Links {
		if strings.Contains(text, l) || strings.Contains(text, strings.SplitN(l, "?", 2)[0]) {
			add(l)
		}
	}
	var joined strings.Builder
	for i, l := range lines {
		joined.WriteString(l)
		// A row the text wrapped from continues on the next one.
		if !s.Wrapped(i) || i == len(lines)-1 {
			joined.WriteString("\n")
		}
	}
	for _, u := range urlRe.FindAllString(joined.String(), -1) {
		add(u)
	}
	return out
}

// title picks the question among the rows above a menu: the last one asking
// (ending in ? or :), else the longest of the last three. Without a menu, the first row.
func title(rows []string, isMenu bool) int {
	if !isMenu {
		return 0
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if strings.HasSuffix(rows[i], "?") || strings.HasSuffix(rows[i], ":") {
			return i
		}
	}
	best := len(rows) - 1
	for i := len(rows) - 1; i >= 0 && i >= len(rows)-3; i-- {
		if len(rows[i]) > len(rows[best]) {
			best = i
		}
	}
	return best
}

// digitCol is where a numbered option's number starts, after any marker.
func digitCol(line string) int {
	for i, r := range []rune(line) {
		if r >= '0' && r <= '9' {
			return i
		}
	}
	return -1
}
