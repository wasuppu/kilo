package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	BACKSPACE  = 127
	ARROW_LEFT = iota + 1000
	ARROW_RIGHT
	ARROW_UP
	ARROW_DOWN
	DEL_KEY
	HOME_KEY
	END_KEY
	PAGE_UP
	PAGE_DOWN
	KILO_VERSION    = "0.0.1"
	KILO_TAB_STOP   = 8
	KILO_QUIT_TIMES = 3
)

const (
	HL_HIGHLIGHT_NUMBERS = (1 << 0)
	HL_HIGHLIGHT_STRINGS = (1 << 1)
)

const (
	HL_NORMAL = iota
	HL_NUMBER
	HL_STRING
	HL_COMMENT
	HL_MLCOMMENT
	HL_KEYWORD1
	HL_KEYWORD2
	HL_MATCH
)

type editorSyntax struct {
	filetype               string
	filematch              []string
	keywords               []string
	singlelineCommentStart string
	multilineCommentStart  string
	multilineCommentEnd    string
	flags                  int
}

type erow struct {
	idx           int
	size          int
	rsize         int
	chars         []rune
	render        []rune
	hl            []uint
	hlOpenComment bool
}

type editorConfig struct {
	cx, cy        int
	rx            int
	screenrows    int
	screencols    int
	rowoff        int
	coloff        int
	numrows       int
	rows          []erow
	dirty         int
	filename      string
	statusmsg     string
	statusmsgTime time.Time
	syntax        *editorSyntax
	state         *State
}

var (
	kiloQuitTimes = KILO_QUIT_TIMES
	lastMatch     = -1
	direction     = 1
	savedHl       = []uint{}
	savedHlLine   = -1
)

var E editorConfig
var reader = bufio.NewReader(os.Stdin)
var writer = bufio.NewWriter(os.Stdout)
var CTRL_KEY = func(k rune) rune { return k & 0x1f }

var C_HL_extensions = []string{".c", ".h", ".cpp"}
var C_HL_keywords = []string{
	"switch", "if", "while", "for", "break", "continue", "return", "else",
	"struct", "union", "typedef", "static", "enum", "class", "case",
	"int|", "long|", "double|", "float|", "char|", "unsigned|", "signed|",
	"void|",
}

var HLDB = []editorSyntax{{
	"c",
	C_HL_extensions,
	C_HL_keywords,
	"//", "/*", "*/",
	HL_HIGHLIGHT_NUMBERS | HL_HIGHLIGHT_STRINGS,
}}

/*** terminal ***/
func getCursorPosition() (int, int, error) {
	rows, cols := 0, 0
	cursorErr := errors.New("can't get cursor position")
	buf := []rune{}
	if write("\x1b[6n") != 4 {
		return rows, cols, cursorErr
	}
	writer.Flush()
	r, n, _ := reader.ReadRune()
	for n != 0 {
		if r == 'R' {
			break
		}
		buf = append(buf, r)
		r, n, _ = reader.ReadRune()
	}

	if buf[0] != '\x1b' || buf[1] != '[' {
		return rows, cols, cursorErr
	}

	fmt.Sscanf(string(buf[2:]), "%d;%d", &rows, &cols)

	return rows, cols, nil
}

func editorGetWindowSize() (int, int, error) {
	if write("\x1b[999C\x1b[999B") != 12 {
		return 0, 0, fmt.Errorf("can't get window size")
	}

	return getCursorPosition()
}

/*** syntax highlighting ***/
func editorUpdateSyntax(row *erow) {
	row.hl = make([]uint, row.rsize)
	for i := 0; i < row.rsize; i++ {
		row.hl[i] = HL_NORMAL
	}
	if E.syntax == nil {
		return
	}

	keywords := E.syntax.keywords
	scs := E.syntax.singlelineCommentStart
	mcs := E.syntax.multilineCommentStart
	mce := E.syntax.multilineCommentEnd

	var prevHl uint
	prevSep := true
	var inString rune = 0
	inComment := row.idx > 0 && E.rows[row.idx-1].hlOpenComment

	i := 0
	for i < row.rsize {
		r := row.render[i]

		if i > 0 {
			prevHl = row.hl[i-1]
		} else {
			prevHl = HL_NORMAL
		}

		if len(scs) > 0 && inString == 0 && !inComment {
			if strings.HasPrefix(string(row.render[i:]), scs) {
				for j := i; j < row.rsize; j++ {
					row.hl[j] = HL_COMMENT
				}
				break
			}
		}

		if len(mcs) > 0 && len(mce) > 0 && inString == 0 {
			if inComment {
				row.hl[i] = HL_MLCOMMENT
				if strings.HasPrefix(string(row.render[i:]), mce) {
					for n := i; n < i+len(mce); n++ {
						row.hl[n] = HL_MLCOMMENT
					}
					i += len(mce)
					inComment = false
					prevSep = true
					continue
				} else {
					i++
					continue
				}
			} else if strings.HasPrefix(string(row.render[i:]), mcs) {
				for n := i; n < i+len(mcs); n++ {
					row.hl[n] = HL_MLCOMMENT
				}
				i += len(mcs)
				inComment = true
				continue
			}
		}

		if E.syntax.flags&HL_HIGHLIGHT_STRINGS != 0 {
			if inString != 0 {
				row.hl[i] = HL_STRING
				if r == '\\' && i+1 < row.rsize {
					row.hl[i+1] = HL_STRING
					i += 2
					continue
				}

				if r == inString {
					inString = 0
				}
				i++
				prevSep = false
				continue
			} else {
				if r == '"' || r == '\'' {
					inString = r
					row.hl[i] = HL_STRING
					i++
					continue
				}
			}
		}

		if E.syntax.flags&HL_HIGHLIGHT_NUMBERS != 0 {
			if unicode.IsDigit(r) && (prevSep || prevHl == HL_NUMBER) || (r == '.' && prevHl == HL_NUMBER) {
				row.hl[i] = HL_NUMBER
				i++
				prevSep = false
				continue
			}
		}

		if prevSep {
			var j int
			for _, keyword := range keywords {
				klen := len(keyword)
				kw2 := keyword[klen-1] == '|'
				if kw2 {
					klen--
					keyword = keyword[:klen]
				}
				if strings.HasPrefix(string(row.render[i:]), keyword) && isSeparator(row.render[i+klen]) {
					for n := i; n < i+klen; n++ {
						if kw2 {
							row.hl[n] = HL_KEYWORD2
						} else {
							row.hl[n] = HL_KEYWORD1
						}
					}
					i += klen
					break
				}
				j++
			}

			if j != len(keywords)-1 {
				prevSep = false
				continue
			}
		}

		prevSep = isSeparator(r)
		i++
	}

	changed := row.hlOpenComment != inComment
	row.hlOpenComment = inComment
	if changed && row.idx+1 < E.numrows {
		editorUpdateSyntax(&E.rows[row.idx+1])
	}

}

func editorSyntaxToColor(hl uint) int {
	switch hl {
	case HL_NUMBER:
		return 31
	case HL_STRING:
		return 35
	case HL_COMMENT, HL_MLCOMMENT:
		return 36
	case HL_KEYWORD1:
		return 33
	case HL_KEYWORD2:
		return 32
	case HL_MATCH:
		return 34
	default:
		return 37
	}
}

func editorSelectSyntaxHighlight() {
	if E.filename == "" {
		return
	}

	for _, s := range HLDB {
		for _, suffix := range s.filematch {
			if strings.HasSuffix(E.filename, suffix) {
				E.syntax = &s

				for filerow := 0; filerow < E.numrows; filerow++ {
					editorUpdateRow(&E.rows[filerow])
				}

				return
			}
		}
	}
}

/*** output ***/
func editorScroll() {
	E.rx = E.cx
	if E.cy < E.numrows {
		E.rx = editorRowCxToRx(&E.rows[E.cy], E.cx)
	}

	if E.cy < E.rowoff {
		E.rowoff = E.cy
	}
	if E.cy >= E.rowoff+E.screenrows {
		E.rowoff = E.cy - E.screenrows + 1
	}
	if E.rx < E.coloff {
		E.coloff = E.rx
	}
	if E.rx >= E.coloff+E.screencols {
		E.coloff = E.rx - E.screencols + 1
	}
}

func editorDrawRows(ab *bytes.Buffer) {
	for y := 0; y < E.screenrows; y++ {
		filerow := y + E.rowoff
		// draw ~ after the text buffer
		if filerow >= E.numrows {
			// welcome message
			if E.numrows == 0 && y == E.screenrows/3 {
				welcome := fmt.Sprintf("Kilo editor -- version %s", KILO_VERSION)
				welcomelen := min(len(welcome), E.screencols)
				padding := (E.screencols - welcomelen) / 2
				if padding > 0 {
					ab.WriteString("~")
					padding--
				}

				for padding > 0 {
					ab.WriteString(" ")
					padding--
				}
				ab.WriteString(welcome[0:welcomelen])
			} else {
				ab.WriteString("~")
			}
		} else {
			ln := E.rows[filerow].rsize - E.coloff

			if ln < 0 {
				ln = 0
			}
			if ln > E.screencols {
				ln = E.screencols
			}

			rs := E.rows[filerow].render[E.coloff:]
			hl := E.rows[filerow].hl[E.coloff:]

			currentColor := -1
			for j := 0; j < ln; j++ {
				if unicode.IsControl(rs[j]) {
					var sym rune
					if rs[j] <= 26 {
						sym = '@'
					} else {
						sym = '?'
					}
					ab.WriteString("\x1b[7m")
					ab.WriteRune(sym)
					ab.WriteString("\x1b[m")
					if currentColor != -1 {
						fmt.Fprintf(ab, "\x1b[%dm", currentColor)
					}
				} else if hl[j] == HL_NORMAL {
					if currentColor != -1 {
						ab.WriteString("\x1b[39m")
						currentColor = -1
					}
					ab.WriteRune(rs[j])
				} else {
					color := editorSyntaxToColor(hl[j])
					if color != currentColor {
						currentColor = color
						buf := fmt.Sprintf("\x1b[%dm", color)
						ab.WriteString(buf)
						ab.WriteRune(rs[j])
					} else {
						ab.WriteRune(rs[j])
					}
				}
			}

			ab.WriteString("\x1b[39m")
		}

		ab.WriteString("\x1b[K")
		ab.WriteString("\r\n")
	}
}

func editorDrawStatusBar(ab *bytes.Buffer) {
	ab.WriteString("\x1b[7m")

	filename := E.filename
	if filename == "" {
		filename = "[No Name]"
	}
	status := fmt.Sprintf("%.20s - %d lines", filename, E.numrows)
	if E.dirty != 0 {
		status += "(modified)"
	}
	ln := min(lenr(status), E.screencols)
	ab.WriteString(subr(status, ln))

	filetype := "no ft"
	if E.syntax != nil {
		filetype = E.syntax.filetype
	}
	rstatus := fmt.Sprintf("%s | %d/%d lines", filetype, E.cy+1, E.numrows)

	rln := len(rstatus)
	for ln < E.screencols {
		if E.screencols-ln == rln {
			ab.WriteString(rstatus)
			break
		} else {
			ab.WriteString(" ")
			ln++
		}
	}
	ab.WriteString("\x1b[m")
	ab.WriteString("\r\n")
}

func editorDrawMessageBar(ab *bytes.Buffer) {
	ab.WriteString("\x1b[K")
	msglen := min(lenr(E.statusmsg), E.screencols)
	if msglen > 0 && (time.Since(E.statusmsgTime) < 5*time.Second) {
		ab.WriteString(subr(E.statusmsg, msglen))
	}
}

func editorRefreshScreen() {
	editorScroll()

	ab := bytes.NewBuffer([]byte{})
	ab.WriteString("\x1b[?25l")
	ab.WriteString("\x1b[H")

	editorDrawRows(ab)
	editorDrawStatusBar(ab)
	editorDrawMessageBar(ab)

	fmt.Fprintf(ab, "\x1b[%d;%dH", (E.cy-E.rowoff)+1, (E.rx-E.coloff)+1)

	ab.WriteString("\x1b[?25h")
	_, err := ab.WriteTo(os.Stdout)
	die("write to stdout", err)
}

func editorSetStatusMessage(format string, args ...any) {
	E.statusmsg = fmt.Sprintf(format, args...)
	E.statusmsgTime = time.Now()
}

/*** input ***/
func editorPrompt(prompt string, callback func(string, rune)) string {
	var buf []rune

	for {
		editorSetStatusMessage(prompt, string(buf))
		editorRefreshScreen()

		r := editorReadKey()
		if r == DEL_KEY || r == CTRL_KEY('h') || r == BACKSPACE {
			if len(buf) > 0 {
				buf = buf[:len(buf)-1]
			}
		} else if r == '\x1b' {
			editorSetStatusMessage("")
			if callback != nil {
				callback(string(buf), r)
			}
			return ""
		} else if r == '\r' {
			if len(buf) != 0 {
				editorSetStatusMessage("")
				if callback != nil {
					callback(string(buf), r)
				}
				return string(buf)
			}
		} else if !unicode.IsControl(r) && r < 128 {
			buf = append(buf, r)
		}

		if callback != nil {
			callback(string(buf), r)
		}
	}
}

func editorMoveCursor(key rune) {
	var row *erow
	if E.cy < E.numrows {
		row = &E.rows[E.cy]
	}
	switch key {
	case ARROW_LEFT:
		if E.cx != 0 {
			E.cx--
		} else if E.cy > 0 { // move to the end of the previous line
			E.cy--
			E.cx = E.rows[E.cy].size
		}
	case ARROW_RIGHT:
		if row != nil && E.cx < row.size {
			E.cx++
		} else if row != nil && E.cx == row.size { // go to the beginning of the next line
			E.cy++
			E.cx = 0
		}
	case ARROW_UP:
		if E.cy != 0 {
			E.cy--
		}
	case ARROW_DOWN:
		if E.cy != E.numrows {
			E.cy++
		}
	}

	if E.cy < E.numrows {
		row = &E.rows[E.cy]
	}
	if row != nil && E.cx > row.size {
		E.cx = row.size
	}
}

func editorReadKey() rune {
	r, _, err := reader.ReadRune()
	die("read", err)

	n := reader.Buffered()
	if n > 0 && r == '\x1b' {
		var seq []byte = make([]byte, 3)
		n, _ := reader.Read(seq[0:1])
		if n != 1 {
			return '\x1b'
		}
		n, _ = reader.Read(seq[1:2])
		if n != 1 {
			return '\x1b'
		}

		switch seq[0] {
		case '[':
			if seq[1] >= '0' && seq[1] <= '9' {
				n, _ := reader.Read(seq[2:])
				if n != 1 {
					return '\x1b'
				}
				if seq[2] == '~' {
					switch seq[1] {
					case '1':
						return HOME_KEY
					case '3':
						return DEL_KEY
					case '4':
						return END_KEY
					case '5':
						return PAGE_UP
					case '6':
						return PAGE_DOWN
					case '7':
						return HOME_KEY
					case '8':
						return END_KEY
					}
				}
			} else {
				switch seq[1] {
				case 'A':
					return ARROW_UP
				case 'B':
					return ARROW_DOWN
				case 'C':
					return ARROW_RIGHT
				case 'D':
					return ARROW_LEFT
				case 'H':
					return HOME_KEY
				case 'F':
					return END_KEY
				}
			}
		case 'O':
			switch seq[1] {
			case 'H':
				return HOME_KEY
			case 'F':
				return END_KEY
			}
		}

		return '\x1b'
	}

	return r
}

func editorProcessKeypress() {
	r := editorReadKey()
	switch r {
	case ARROW_UP, ARROW_DOWN, ARROW_LEFT, ARROW_RIGHT:
		editorMoveCursor(r)
	case HOME_KEY:
		E.cx = 0
	case END_KEY:
		if E.cy < E.numrows {
			E.cx = E.rows[E.cy].size
		}
	case PAGE_UP, PAGE_DOWN:
		switch r {
		case PAGE_UP:
			E.cy = E.rowoff
		case PAGE_DOWN:
			E.cy = min(E.rowoff+E.screenrows-1, E.numrows)
		}

		times := E.screenrows
		for times > 0 {
			times--
			if r == PAGE_UP {
				editorMoveCursor(ARROW_UP)
			} else {
				editorMoveCursor(ARROW_DOWN)
			}
		}
	case '\x1b':
	case '\r':
		editorInsertNewline()
	case CTRL_KEY('q'):
		if E.dirty != 0 && kiloQuitTimes > 0 {
			editorSetStatusMessage("WARNING!!! File has unsaved changes. Press Ctrl-Q %d more times to quit.", kiloQuitTimes)
			kiloQuitTimes--
			return
		}
		restore(E.state)
		clearScreen()
		os.Exit(0)
	case CTRL_KEY('s'):
		editorSave()
	case BACKSPACE, CTRL_KEY('h'), DEL_KEY:
		if r == DEL_KEY {
			editorMoveCursor(ARROW_RIGHT)
		}
		editorDelChar()
	case CTRL_KEY('l'):
	case CTRL_KEY('f'):
		editorFind()
	default:
		editorInsertChar(r)
	}

	kiloQuitTimes = KILO_QUIT_TIMES
}

/*** row operations ***/
func editorRowCxToRx(row *erow, cx int) int {
	rx := 0
	for j := range cx {
		if j < row.size && row.chars[j] == '\t' {
			rx += (KILO_TAB_STOP - 1) - (rx % KILO_TAB_STOP)
		}
		ln := utf8.RuneLen(row.chars[j])
		if j < row.size && ln == 3 {
			rx += 1
		}
		rx++
	}
	return rx
}

func editorRowRxToCx(row *erow, rx int) int {
	curRx := 0
	var cx int

	for cx = 0; cx < row.size; cx++ {
		if row.chars[cx] == '\t' {
			curRx += (KILO_TAB_STOP - 1) - (curRx % KILO_TAB_STOP)
		}

		ln := utf8.RuneLen(row.chars[cx])
		if ln == 3 {
			curRx += 1
		}

		curRx++
		if curRx > rx {
			break
		}
	}
	return cx
}

func editorUpdateRow(row *erow) {
	tabs := 0
	for _, c := range row.chars {
		if c == '\t' {
			tabs++
		}
	}

	render := make([]rune, row.size+tabs*(KILO_TAB_STOP-1))
	idx := 0
	for _, r := range row.chars {
		if r == '\t' {
			render[idx] = ' '
			idx++
			for idx%KILO_TAB_STOP != 0 {
				render[idx] = ' '
				idx++
			}
		} else {
			render[idx] = r
			idx++
		}
	}
	row.render = render
	row.rsize = idx
	editorUpdateSyntax(row)
}

func editorInsertRow(at int, s string) {
	if at < 0 || at > E.numrows {
		return
	}

	row := erow{idx: at, chars: []rune(s), size: lenr(s)}
	editorUpdateRow(&row)

	rows := make([]erow, E.numrows-at+1)
	copy(rows[1:], E.rows[at:])
	rows[0] = row
	E.rows = append(E.rows[:at], rows...)

	for j := at + 1; j <= E.numrows; j++ {
		E.rows[j].idx++
	}

	E.numrows++
	E.dirty++
}

func editorDelRow(at int) {
	if at < 0 || at >= E.numrows {
		return
	}
	copy(E.rows[at:], E.rows[at+1:])
	for j := at; j <= E.numrows-1; j++ {
		E.rows[j].idx--
	}
	E.numrows--
	E.dirty++
}

func editorRowInsertChar(row *erow, at int, r rune) {
	if at < 0 || at > row.size {
		return
	}
	chars := make([]rune, row.size-at+1)
	copy(chars[1:], row.chars[at:])
	chars[0] = r
	row.size++
	row.chars = append(row.chars[:at], chars...)
	editorUpdateRow(row)
	E.dirty++
}

func editorRowAppendString(row *erow, s []rune) {
	row.chars = append(row.chars, s...)
	row.size = len(row.chars)
	editorUpdateRow(row)
	E.dirty++
}

func editorRowDelChar(row *erow, at int) {
	if at < 0 || at >= row.size {
		return
	}
	row.chars = append(row.chars[:at], row.chars[at+1:]...)
	row.size--
	editorUpdateRow(row)
	E.dirty++
}

/*** editor operations ***/
func editorInsertChar(r rune) {
	if E.cy == E.numrows {
		editorInsertRow(E.numrows, "")
	}
	editorRowInsertChar(&E.rows[E.cy], E.cx, r)
	E.cx++
}

func editorInsertNewline() {
	if E.cx == 0 {
		editorInsertRow(E.cy, "")
	} else {
		row := &E.rows[E.cy]
		editorInsertRow(E.cy+1, string(row.chars[E.cx:]))
		E.rows[E.cy].chars = E.rows[E.cy].chars[:E.cx]
		E.rows[E.cy].size = len(E.rows[E.cy].chars)
		editorUpdateRow(&E.rows[E.cy])
	}
	E.cy++
	E.cx = 0
}

func editorDelChar() {
	if E.cy == E.numrows {
		return
	}
	if E.cx == 0 && E.cy == 0 {
		return
	}
	row := &E.rows[E.cy]
	if E.cx > 0 {
		editorRowDelChar(row, E.cx-1)
		E.cx--
	} else {
		E.cx = E.rows[E.cy-1].size
		editorRowAppendString(&E.rows[E.cy-1], row.chars)
		editorDelRow(E.cy)
		E.cy--
	}
}

/*** file i/o ***/
func editorRowsToString() (string, int) {
	totlen := 0
	buf := ""
	for _, row := range E.rows {
		totlen += row.size + 1
		buf += string(row.chars) + "\n"
	}
	return buf, totlen
}

func editorOpen(filename string) {
	E.filename = filename
	editorSelectSyntaxHighlight()

	file, err := os.Open(filename)
	die("open file", err)
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		linelen := len(line)
		for linelen > 0 && (line[linelen-1] == '\n' || line[linelen-1] == '\r') {
			linelen--
		}
		editorInsertRow(E.numrows, line[:linelen])
	}
	E.dirty = 0
}

func editorSave() {
	if E.filename == "" {
		E.filename = editorPrompt("Save as: %s (ESC to cancel)", nil)
		if E.filename == "" {
			editorSetStatusMessage("Save aborted")
			return
		}
		editorSelectSyntaxHighlight()
	}
	buf, len := editorRowsToString()
	fp, err := os.OpenFile(E.filename, os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		editorSetStatusMessage("Can't save! file open error %s", err)
		return
	}
	defer fp.Close()

	n, err := io.WriteString(fp, buf)
	if err != nil {
		editorSetStatusMessage("Can't save! I/O error %s", err)
		return
	}

	if n == len {
		editorSetStatusMessage("%d bytes written to disk", len)
	} else {
		editorSetStatusMessage("wanted to write %d bytes to file, wrote %d", len, n)
	}
	E.dirty = 0
}

/*** find ***/
func editorFindCallback(query string, key rune) {
	if len(savedHl) > 0 {
		copy(E.rows[savedHlLine].hl, savedHl)
		savedHl = []uint{}
	}

	switch key {
	case '\r', '\x1b':
		lastMatch = -1
		direction = 1
		return
	case ARROW_RIGHT, ARROW_DOWN:
		direction = 1
	case ARROW_LEFT, ARROW_UP:
		direction = -1
	default:
		lastMatch = -1
		direction = 1
	}

	if lastMatch == -1 {
		direction = 1
	}

	current := lastMatch
	for i := 0; i < E.numrows; i++ {
		current += direction
		switch current {
		case -1:
			current = E.numrows - 1
		case E.numrows:
			current = 0
		}

		row := &E.rows[current]
		match := strings.Index(string(row.render), query)
		if match != -1 {
			lastMatch = current
			E.cy = current
			E.cx = editorRowRxToCx(row, match)
			E.rowoff = E.numrows

			savedHlLine = current
			savedHl = make([]uint, row.rsize)
			copy(savedHl, row.hl)

			for i := match; i < match+len(query); i++ {
				row.hl[i] = HL_MATCH
			}
			break
		}
	}

}

func editorFind() {
	savedCx := E.cx
	savedCy := E.cy
	savedCloff := E.coloff
	savedRowoff := E.rowoff

	query := editorPrompt("Search: %s (Use ESC/Arrows/Enter)", editorFindCallback)
	if query != "" {
		return
	} else {
		E.cx = savedCx
		E.cy = savedCy
		E.coloff = savedCloff
		E.rowoff = savedRowoff
	}
}

/*** init ***/
func initEditor() {
	var err error
	E.screencols, E.screenrows, err = getSize()
	if err != nil || E.screencols == 0 || E.screenrows == 0 {
		E.screencols, E.screenrows, err = editorGetWindowSize()
		die("ansi get windows size", err)
	}
	E.screenrows -= 2
}

func main() {
	var err error
	E.state, err = makeRaw()
	die("makeRaw", err)
	defer func() { restore(E.state) }()

	initEditor()
	if len(os.Args) >= 2 {
		editorOpen(os.Args[1])
	}

	editorSetStatusMessage("HELP: Ctrl-S = save | Ctrl-Q = quit | Ctrl-F = find")

	for {
		editorRefreshScreen()
		editorProcessKeypress()
	}
}

/*** utils ***/
func isSeparator(r rune) bool {
	sep := ",.()+-/*=~%<>[];"
	return unicode.IsSpace(r) || strings.ContainsRune(sep, r)
}

func write(format string, args ...any) int {
	n, err := fmt.Fprintf(writer, format, args...)
	die("write to stdout", err)
	return n
}

func lenr(s string) int {
	return len([]rune(s))
}

func subr(s string, l int) string {
	if l <= len(s) && l > 0 {
		return string([]rune(s)[:l])
	}
	return s
}

func die(msg string, err error) {
	if err != nil {
		restore(E.state)
		clearScreen()
		fmt.Fprintf(os.Stderr, "Error: %s: %s\r\n", msg, err)
		os.Exit(1)
	}
}

func clearScreen() {
	fmt.Printf("\x1b[2J")
	fmt.Printf("\x1b[H")
}
