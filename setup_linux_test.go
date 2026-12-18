package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSetupMode(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"\n", "balanced"}, {"0\n2\n", "bonded"}, {"3\n", "redundant"},
	} {
		var screen bytes.Buffer
		w := wizard{in: bufio.NewScanner(strings.NewReader(tc.input)), out: &screen}
		if got, err := w.mode(); err != nil || got != tc.want {
			t.Fatalf("mode = %q, error = %v: %s", got, err, screen.String())
		}
	}
}

func TestSetupNeedsConsent(t *testing.T) {
	for _, text := range []string{"", "\n", "no\n", "q\n"} {
		w := wizard{in: bufio.NewScanner(strings.NewReader(text)), out: &bytes.Buffer{}}
		err := w.confirm("Install?")
		if err == nil || (text != "" && !errors.Is(err, context.Canceled)) {
			t.Fatalf("did not cancel on %q: %v", text, err)
		}
	}
}
