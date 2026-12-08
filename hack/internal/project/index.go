package project

import "sync"

// Interner deduplicates strings that repeat across objects: kinds, namespaces,
// label keys and values, condition reasons.
type Interner struct {
	mu sync.Mutex
	m  map[string]string
}

func NewInterner() *Interner { return &Interner{m: map[string]string{}} }

// S returns the canonical copy of s.
func (in *Interner) S(s string) string {
	if s == "" {
		return ""
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if v, ok := in.m[s]; ok {
		return v
	}
	v := string(append([]byte(nil), s...))
	in.m[v] = v
	return v
}

// Index holds every projection, keyed by UID.
type Index struct {
	mu   sync.RWMutex
	objs map[string]*Obj
	In   *Interner
}

func NewIndex() *Index { return &Index{objs: map[string]*Obj{}, In: NewInterner()} }

func (ix *Index) Put(o Obj) {
	ix.mu.Lock()
	ix.objs[o.UID] = &o
	ix.mu.Unlock()
}

func (ix *Index) Delete(uid string) {
	ix.mu.Lock()
	delete(ix.objs, uid)
	ix.mu.Unlock()
}

func (ix *Index) Len() int {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return len(ix.objs)
}

// All returns a copy of every projection.
func (ix *Index) All() []Obj {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	out := make([]Obj, 0, len(ix.objs))
	for _, o := range ix.objs {
		out = append(out, *o)
	}
	return out
}
