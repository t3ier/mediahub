// Package logbuf garde les derniers messages de journal en mémoire pour les afficher dans l'interface.
package logbuf

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

type Entry struct {
	At    time.Time
	Level slog.Level
	Text  string
}

type Buffer struct {
	mu   sync.Mutex
	max  int
	list []Entry
}

func New(max int) *Buffer { return &Buffer{max: max} }

func (b *Buffer) add(e Entry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.list = append(b.list, e)
	if len(b.list) > b.max {
		b.list = b.list[len(b.list)-b.max:]
	}
}

// Entries renvoie les messages du plus récent au plus ancien, filtrés par niveau minimal.
func (b *Buffer) Entries(min slog.Level) []Entry {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []Entry
	for i := len(b.list) - 1; i >= 0; i-- {
		if b.list[i].Level >= min {
			out = append(out, b.list[i])
		}
	}
	return out
}

// Handler envoie chaque message à next et en garde une copie dans le tampon.
func (b *Buffer) Handler(next slog.Handler) slog.Handler { return &handler{b: b, next: next} }

type handler struct {
	b     *Buffer
	next  slog.Handler
	attrs []slog.Attr
}

func (h *handler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

func (h *handler) Handle(ctx context.Context, r slog.Record) error {
	var sb strings.Builder
	sb.WriteString(r.Message)
	add := func(a slog.Attr) { fmt.Fprintf(&sb, " %s=%v", a.Key, a.Value) }
	for _, a := range h.attrs {
		add(a)
	}
	r.Attrs(func(a slog.Attr) bool { add(a); return true })
	h.b.add(Entry{At: r.Time, Level: r.Level, Text: sb.String()})
	return h.next.Handle(ctx, r)
}

func (h *handler) WithAttrs(a []slog.Attr) slog.Handler {
	return &handler{b: h.b, next: h.next.WithAttrs(a), attrs: append(append([]slog.Attr{}, h.attrs...), a...)}
}

func (h *handler) WithGroup(n string) slog.Handler {
	return &handler{b: h.b, next: h.next.WithGroup(n), attrs: h.attrs}
}
