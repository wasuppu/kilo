package main

import (
	"syscall"
)

const (
	TCSETSF = 0x5404
)

type Winsize struct {
	Row    uint16
	Col    uint16
	Xpixel uint16
	Ypixel uint16
}

type Termios syscall.Termios

// State contains the state of a terminal.
type State struct {
	termios Termios
}

func makeRaw() (*State, error) {
	var oldState State
	termios, err := IoctlGetTermios(syscall.Stdin, syscall.TCGETS)
	if err != nil {
		return nil, err
	} else {
		oldState.termios = *termios
	}

	termios.Iflag &^= syscall.IXON | syscall.ICRNL | syscall.BRKINT | syscall.INPCK | syscall.ISTRIP
	termios.Oflag &^= syscall.OPOST
	termios.Cflag |= syscall.CS8
	termios.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.ISIG | syscall.IEXTEN

	termios.Cc[syscall.VMIN] = 1
	termios.Cc[syscall.VTIME] = 0

	return &oldState, IoctlSetTermios(syscall.Stdin, TCSETSF, termios)
}

func restore(state *State) error {
	return IoctlSetTermios(syscall.Stdin, TCSETSF, &state.termios)
}

func getSize() (width, height int, err error) {
	ws, err := IoctlGetWinsize(syscall.Stdin, syscall.TIOCGWINSZ)
	if err != nil {
		return 0, 0, err
	}
	return int(ws.Col), int(ws.Row), nil
}
