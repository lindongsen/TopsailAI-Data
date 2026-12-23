package filetool

import (
	"io"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReadTextWindowBoundsAndSuffix(t *testing.T) {
	text, truncated, binary, err := ReadTextWindow(strings.NewReader(strings.Repeat("a", 100)), 40)
	if err != nil || binary {
		t.Fatalf("unexpected error or binary flag: err=%v binary=%v", err, binary)
	}
	if !truncated {
		t.Fatal("expected the read to be marked truncated")
	}
	if len(text) != 40+len(TruncateSuffix) || !strings.HasSuffix(text, TruncateSuffix) {
		t.Fatalf("unexpected truncated text: %q", text)
	}
}

func TestReadTextWindowFitsWholeFile(t *testing.T) {
	text, truncated, binary, err := ReadTextWindow(strings.NewReader("# Title\n"), 100)
	if err != nil || truncated || binary || text != "# Title\n" {
		t.Fatalf("unexpected result: text=%q truncated=%v binary=%v err=%v", text, truncated, binary, err)
	}
}

func TestReadTextWindowCutsOnRuneBoundary(t *testing.T) {
	source := "a" + strings.Repeat("é", 10)
	text, truncated, binary, err := ReadTextWindow(strings.NewReader(source), 6)
	if err != nil || binary || !truncated {
		t.Fatalf("unexpected result: err=%v binary=%v truncated=%v", err, binary, truncated)
	}
	body := strings.TrimSuffix(text, TruncateSuffix)
	if !utf8.ValidString(body) {
		t.Fatalf("a rune was cut in half: %q", body)
	}
}

func TestReadTextWindowDetectsBinary(t *testing.T) {
	text, truncated, binary, err := ReadTextWindow(strings.NewReader("\x00\x01\x02payload"), 100)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !binary || text != "" || truncated {
		t.Fatalf("expected binary with empty text: text=%q binary=%v truncated=%v", text, binary, truncated)
	}
}

func TestReadTextWindowFallsBackToDefaultLimit(t *testing.T) {
	big := io.LimitReader(strings.NewReader(strings.Repeat("b", 50000)), 50000)
	text, truncated, binary, err := ReadTextWindow(big, 0)
	if err != nil || binary || !truncated {
		t.Fatalf("unexpected result: err=%v binary=%v truncated=%v", err, binary, truncated)
	}
	if len(text) != DefaultTruncateLimit+len(TruncateSuffix) {
		t.Fatalf("expected the default limit window, got %d bytes", len(text))
	}
}
