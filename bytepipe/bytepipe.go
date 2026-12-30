package bytepipe

import (
	"bytes"
	"io"
	"sync"
)

// Bound memory even when a child never prints a newline.
const maxLine = 1 << 20

// BytePipe frames arbitrary writes into newline-terminated log records.
type BytePipe struct {
	Ready   chan string
	mu      sync.Mutex
	pending bytes.Buffer
	closed  bool
}

func New() *BytePipe { return &BytePipe{Ready: make(chan string, 1)} }

func (bp *BytePipe) Write(p []byte) (int, error) {
	bp.mu.Lock()
	defer bp.mu.Unlock()
	if bp.closed {
		return 0, io.ErrClosedPipe
	}
	n := len(p)
	for len(p) > 0 {
		if bp.pending.Len() == maxLine {
			bp.flush()
			// A newline just beyond the limit terminates this record, not a blank one.
			if p[0] == '\n' {
				p = p[1:]
				continue
			}
		}
		size := maxLine - bp.pending.Len()
		if size > len(p) {
			size = len(p)
		}
		if i := bytes.IndexByte(p[:size], '\n'); i >= 0 {
			size = i + 1
		}
		bp.pending.Write(p[:size])
		p = p[size:]
		if bp.pending.Bytes()[bp.pending.Len()-1] == '\n' {
			bp.flush()
		}
	}
	return n, nil
}
func (bp *BytePipe) flush() {
	if bp.pending.Bytes()[bp.pending.Len()-1] != '\n' {
		bp.pending.WriteByte('\n')
	}
	bp.Ready <- bp.pending.String()
	bp.pending.Reset()
}
func (bp *BytePipe) Close() {
	bp.mu.Lock()
	defer bp.mu.Unlock()
	if bp.closed {
		return
	}
	bp.closed = true
	if bp.pending.Len() > 0 {
		bp.flush()
	}
	close(bp.Ready)
}
