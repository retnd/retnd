package keycustody

import (
	"context"
	"fmt"
	"sync"

	"github.com/retnd/retnd/core/internal/secretref"
)

type sessionKey struct{}

type session struct {
	mu      sync.Mutex
	entries map[string]*sessionEntry
	closed  bool
}

type sessionEntry struct {
	once     sync.Once
	material []byte
	err      error
	lost     bool
}

func WithResolutionSession(ctx context.Context) (context.Context, func()) {
	if s, ok := ctx.Value(sessionKey{}).(*session); ok && s.open() {
		return ctx, func() {}
	}
	s := &session{entries: map[string]*sessionEntry{}}
	return context.WithValue(ctx, sessionKey{}, s), s.end
}

func (s *session) open() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed
}

func (s *session) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, e := range s.entries {
		zero(e.material)
		e.material = nil
	}
	s.entries = nil
}

func (s *session) resolve(ctx context.Context, ref secretref.Ref) ([]byte, bool, error) {
	k := refKey(ref)
	if k == "" {
		return nil, false, nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, false, nil
	}
	e := s.entries[k]
	if e == nil {
		e = &sessionEntry{}
		s.entries[k] = e
	}
	s.mu.Unlock()

	ran := false
	e.once.Do(func() {
		ran = true
		secret, err := secretref.Resolve(ctx, ref)
		var material []byte
		if err == nil {
			material = []byte(secret.Reveal())
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed {
			zero(material)
			e.lost = true
			return
		}
		e.material, e.err = material, secretref.Brief(err)
	})

	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.closed || e.lost:
		return nil, false, nil
	case e.err != nil && ran:
		return nil, true, e.err
	case e.err != nil:
		return nil, true, fmt.Errorf("%w (as resolved earlier in this run)", e.err)
	default:
		return append([]byte(nil), e.material...), true, nil
	}
}
