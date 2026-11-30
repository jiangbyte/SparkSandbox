//go:build linux

package linux

import (
	"io"
	"sync"
)

// limitedWriter 写入时截断，超限后丢弃并标记 OLE。
type limitedWriter struct {
	mu      sync.Mutex
	buf     []byte
	limit   int
	exceeded bool
}

func newLimitedWriter(limitKb int64) *limitedWriter {
	limit := int(limitKb) * 1024
	if limit <= 0 {
		limit = 16 * 1024
	}
	return &limitedWriter{limit: limit}
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.exceeded {
		return len(p), nil
	}
	remain := w.limit - len(w.buf)
	if remain <= 0 {
		w.exceeded = true
		return len(p), nil
	}
	if len(p) > remain {
		w.buf = append(w.buf, p[:remain]...)
		w.exceeded = true
		return len(p), nil
	}
	w.buf = append(w.buf, p...)
	return len(p), nil
}

func (w *limitedWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.buf)
}

func (w *limitedWriter) Exceeded() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.exceeded
}

// copyLimited 把 r 拷到 limitedWriter，忽略 EOF。
func copyLimited(w *limitedWriter, r io.Reader) {
	_, _ = io.Copy(w, r)
}
