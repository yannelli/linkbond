package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

func stty(args ...string) (string, error) {
	cmd := exec.Command("stty", args...)
	cmd.Stdin = os.Stdin
	raw, err := cmd.Output()
	return strings.TrimSpace(string(raw)), err
}

// Narrow terminals and redirected input use the numbered prompts instead.
func (w wizard) menu(question, fallback string, options []string) (string, error) {
	size, _ := stty("size")
	var rows, cols int
	fmt.Sscan(size, &rows, &cols)
	if rows < len(options)+3 || cols < 74 {
		return "", nil
	}
	state, err := stty("-g")
	if err != nil {
		return "", nil
	}
	if _, err = stty("-icanon", "-echo", "-isig", "min", "1", "time", "0"); err != nil {
		return "", nil
	}
	defer stty(state)
	initial, _ := strconv.Atoi(fallback)
	selected := max(0, initial-1)
	fmt.Fprintf(w.out, "\n  %s    \033[2m↑ ↓ or number · Enter to select · q to quit\033[0m\n", question)
	paint := func() {
		for i, text := range options {
			if selected == i {
				w.line("\033[1;36m› %d  %s\033[0m", i+1, text)
			} else {
				w.line("  %d  %s", i+1, text)
			}
		}
	}
	paint()
	var key [1]byte
	escape := false
	for {
		if _, err := io.ReadFull(os.Stdin, key[:]); err != nil {
			return "", err
		}
		c := key[0]
		switch {
		case c == 'q' || c == 'Q' || c == 3 || c == 4:
			return "", context.Canceled
		case c == '\r' || c == '\n':
			return strconv.Itoa(selected + 1), nil
		case c == 27:
			escape = true
			continue
		case escape && (c == '[' || c == 'O'):
			continue
		case escape && c == 'A':
			selected = (selected + len(options) - 1) % len(options)
		case escape && c == 'B':
			selected = (selected + 1) % len(options)
		case c >= '1' && int(c-'1') < len(options):
			selected = int(c - '1')
		default:
			escape = false
			continue
		}
		escape = false
		fmt.Fprintf(w.out, "\033[%dA", len(options))
		paint()
	}
}
