package bytepipe

import (
	"io"
	"reflect"
	"strings"
	"testing"
)

func TestFrameLines(t *testing.T) {
	bp := New()
	long := strings.Repeat("x", 70000)
	got := make(chan []string, 1)
	go func() {
		var lines []string
		for s := range bp.Ready {
			lines = append(lines, s)
		}
		got <- lines
	}()
	for _, chunk := range []string{"hel", "lo\n\n" + long, "END\ntail"} {
		n, err := bp.Write([]byte(chunk))
		if n != len(chunk) || err != nil {
			t.Errorf("write returned %d, %v; want %d", n, err, len(chunk))
		}
	}
	bp.Close()
	bp.Close()
	if !reflect.DeepEqual(<-got, []string{"hello\n", "\n", long + "END\n", "tail\n"}) {
		t.Error("incorrect framing")
	}
	if _, err := bp.Write([]byte("late")); err != io.ErrClosedPipe {
		t.Error(err)
	}
}
func TestLineLimit(t *testing.T) {
	bp := New()
	line := strings.Repeat("x", maxLine)
	go func() { bp.Write([]byte(line)); bp.Write([]byte("\n")); bp.Close() }()
	if <-bp.Ready != line+"\n" {
		t.Error("line truncated")
	}
	if _, ok := <-bp.Ready; ok {
		t.Error("extra record at limit")
	}
}
