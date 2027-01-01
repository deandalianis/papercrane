package main

import (
	"bufio"
	"io"
	"strings"
	"testing"
)

func TestAsk(t *testing.T) {
	for in, want := range map[string]string{"\n": "yes", "y\n": "yes", " YES\r\n": "yes", "n\n": "no", "No\n": "no", "what\nn\n": "no", "n": "no", "": "nobody", "what": "nobody"} {
		got := "no"
		if yes, err := ask(bufio.NewReader(strings.NewReader(in)), io.Discard, "Well?"); err != nil {
			got = "nobody"
		} else if yes {
			got = "yes"
		}
		if got != want {
			t.Errorf("%q: got %v", in, got)
		}
	}
}
