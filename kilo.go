package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
)

var reader = bufio.NewReader(os.Stdin)
var writer = bufio.NewWriter(os.Stdout)

type erow struct {
	chars string
}

type editorConfig struct {
	cx, cy     int
	screenrows int
	screencols int
	numrows    int
	row        erow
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
	KILO_VERSION = "0.0.1"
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
func editorDrawRows(ab *bytes.Buffer) {
	for y := 0; y < E.screenrows; y++ {
		if y >= E.numrows {
			if y == E.screenrows/3 {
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
			l := min(len(E.row.chars), E.screencols)
			ab.WriteString(E.row.chars[:l])
		}

		ab.WriteString("\x1b[K")
		if y < E.screenrows-1 {
			ab.WriteString("\r\n")
		}
	}
}

func editorRefreshScreen() {
	ab := bytes.NewBuffer([]byte{})
	ab.WriteString("\x1b[?25l")
	ab.WriteString("\x1b[H")

	editorDrawRows(ab)

	fmt.Fprintf(ab, "\x1b[%d;%dH", E.cy+1, E.cx+1)

	ab.WriteString("\x1b[?25h")
	_, err := ab.WriteTo(os.Stdout)
	die("write to stdout", err)
}

/*** input ***/
func editorMoveCursor(key rune) {
	switch key {
	case ARROW_LEFT:
		if E.cx > 0 {
			E.cx--
		}
	case ARROW_RIGHT:
		if E.cx < E.screencols-1 {
			E.cx++
		}
	case ARROW_UP:
		if E.cy > 0 {
			E.cy--
		}
	case ARROW_DOWN:
		if E.cy < E.screenrows-1 {
			E.cy++
		}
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
		E.cx = E.screencols - 1
	case PAGE_UP, PAGE_DOWN:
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
		clearScreen()
		os.Exit(0)
	}
}

/*** file i/o ***/
func editorOpen() {
	E.row = erow{"Hello, world!"}
	E.numrows = 1
}

/*** init ***/
func initEditor() {
	E.cx, E.cy = 10, 10

	var err error
	E.screencols, E.screenrows, err = getSize()
	if err != nil || E.screencols == 0 || E.screenrows == 0 {
		E.screencols, E.screenrows, err = editorGetWindowSize()
		die("ansi get windows size", err)
	}
}

func main() {
	state, err := makeRaw()
	die("makeRaw", err)
	defer func() { die("restore", restore(state)) }()

	initEditor()
	editorOpen()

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

func die(msg string, err error) {
	if err != nil {
		clearScreen()
		fmt.Fprintf(os.Stderr, "Error: %s: %s\r\n", msg, err)
		os.Exit(1)
	}
}

func clearScreen() {
	write("\x1b[2J")
	write("\x1b[H")
}
