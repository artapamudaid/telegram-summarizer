package telegram

import (
	"strings"
	"testing"
)

func TestSplitMessage(t *testing.T) {
	short := "hello world"
	if got := SplitMessage(short, 100); len(got) != 1 || got[0] != short {
		t.Fatalf("unexpected split for short message: %v", got)
	}

	msg := strings.Repeat("line\n", 10)
	chunks := SplitMessage(msg, 12)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for i, ch := range chunks {
		if len(ch) > 12 {
			t.Errorf("chunk %d exceeds maxLen: %d", i, len(ch))
		}
	}
	if strings.Join(chunks, "") != msg {
		t.Errorf("rejoined chunks do not match original message")
	}
}
