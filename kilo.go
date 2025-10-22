package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

var reader = bufio.NewReader(os.Stdin)
var writer = bufio.NewWriter(os.Stdout)

type erow struct {
	size   int
	rsize  int
	chars  string
	render string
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
	filename      string
	statusmsg     string
	statusmsgTime time.Time
	state         *State
}

var E editorConfig

var CTRL_KEY = func(k rune) rune { return k & 0x1f }

const (
	ARROW_LEFT = iota + 1000
	ARROW_RIGHT
	ARROW_UP
	ARROW_DOWN
	DEL_KEY
	HOME_KEY
	END_KEY
	PAGE_UP
	PAGE_DOWN
	KILO_VERSION  = "0.0.1"
	KILO_TAB_STOP = 8
)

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
			l := E.rows[filerow].rsize - E.coloff

			if l < 0 {
				l = 0
			} else {
				if l > E.screencols {
					l = E.screencols
				}

				ab.WriteString(E.rows[filerow].render[E.coloff : E.coloff+l])
			}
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
	ln := min(lenr(status), E.screencols)
	ab.WriteString(subr(status, ln))

	rstatus := fmt.Sprintf("%d/%d lines", E.cy+1, E.numrows)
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
		if E.cy > 0 {
			E.cy--
		}
	case ARROW_DOWN:
		if E.cy < E.numrows {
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

	if r == '\x1b' {
		var seq []byte = make([]byte, 3)
		n, _ := reader.Read(seq[:2])
		if n != 2 {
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
	case CTRL_KEY('q'):
		restore(E.state)
		clearScreen()
		os.Exit(0)
	}
}

/*** row operations ***/
func editorRowCxToRx(row *erow, cx int) int {
	rx := 0
	for j := range cx {
		if j < row.size && row.chars[j] == '\t' {
			rx += (KILO_TAB_STOP - 1) - (rx % KILO_TAB_STOP)
		}
		rx++
	}
	return rx
}

func editorUpdateRow(line string) string {
	var tabSpaces = []rune(strings.Repeat(" ", KILO_TAB_STOP))
	render := []rune{}
	for _, r := range line {
		if r == '\t' {
			render = append(render, tabSpaces...)
		} else {
			render = append(render, r)
		}
	}
	return string(render)
}

func editorAppendRow(line string) {
	render := editorUpdateRow(line)
	E.rows = append(E.rows, erow{lenr(line), lenr(render), line, render})
	E.numrows++
}

/*** file i/o ***/
func editorOpen(filename string) {
	E.filename = filename
	file, err := os.Open(filename)
	die("open file", err)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		linelen := len(line)
		for linelen > 0 && (line[linelen-1] == '\n' || line[linelen-1] == '\r') {
			linelen--
		}
		editorAppendRow(line[:linelen])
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

	editorSetStatusMessage("HELP: Ctrl-Q = quit")

	for {
		editorRefreshScreen()
		editorProcessKeypress()
	}
}

/*** utils ***/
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
	write("\x1b[2J")
	write("\x1b[H")
}
