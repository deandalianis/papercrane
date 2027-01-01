package main

import (
	"bufio"
	"io"
	"strings"
	"testing"
)

func TestAsk(t *testing.T) {
	for in, want := range map[string]bool{"\n": true, "y\n": true, " YES\r\n": true, "n\n": false, "No\n": false, "what\nn\n": false, "": true, "n": false, "what": true} {
		if got := ask(bufio.NewReader(strings.NewReader(in)), io.Discard, "Well?"); got != want {
			t.Errorf("%q: got %v", in, got)
		}
	}
}
