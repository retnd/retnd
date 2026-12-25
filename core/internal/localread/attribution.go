package localread

import "time"

type Attributed struct {
	Since   time.Time
	Read    map[string]int64
	Written map[string]int64
}

func (r *Reader) root() *Reader {
	for r.parent != nil {
		r = r.parent
	}
	return r
}

func (r *Reader) Attribute(key func(path string) string) {
	if r == nil {
		return
	}
	r = r.root()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.key = key
}

func (r *Reader) Wrote(path string, n int64) {
	if r == nil || n <= 0 {
		return
	}
	r = r.root()
	key := r.keyFor(path)
	r.mu.Lock()
	r.written[key] += n
	r.mu.Unlock()
}

func (r *Reader) Attributed() Attributed {
	out := Attributed{Read: map[string]int64{}, Written: map[string]int64{}}
	if r == nil {
		return out
	}
	r = r.root()
	r.mu.Lock()
	defer r.mu.Unlock()
	out.Since = r.started
	for k, v := range r.byKey {
		out.Read[k] = v
	}
	for k, v := range r.written {
		out.Written[k] = v
	}
	return out
}

func (r *Reader) keyFor(path string) string {
	r.mu.Lock()
	key := r.key
	r.mu.Unlock()
	if key == nil {
		return ""
	}
	return key(path)
}
