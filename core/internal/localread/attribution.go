package localread

import "time"

type Attributed struct {
	Since   time.Time
	Read    map[string]int64
	Written map[string]int64
}

func (r *Reader) Attribute(key func(path string) string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.key = key
	if r.since.IsZero() {
		r.since = time.Now()
	}
}

func (r *Reader) Wrote(path string, n int64) {
	if r == nil || n <= 0 {
		return
	}
	r.mu.Lock()
	key := r.keyFor(path)
	r.written[key] += n
	r.mu.Unlock()
}

func (r *Reader) Attributed() Attributed {
	out := Attributed{Read: map[string]int64{}, Written: map[string]int64{}}
	if r == nil {
		return out
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out.Since = r.since
	for k, v := range r.byKey {
		out.Read[k] = v
	}
	for k, v := range r.written {
		out.Written[k] = v
	}
	return out
}

func (r *Reader) keyFor(path string) string {
	if r.key == nil {
		return ""
	}
	return r.key(path)
}
