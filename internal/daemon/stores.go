package daemon

import (
	"sync"

	"github.com/chazu/bae64/internal/store"
)

// StoreSet is a simple per-app store cache. The daemon owns one store
// per app id; callers Get-or-Open lazily.
type StoreSet struct {
	mu      sync.Mutex
	dataDir string
	stores  map[string]*store.Store

	// OnNew fires when a fresh store is opened, so the shipper can pick it up.
	OnNew func(*store.Store)
}

func NewStoreSet(dataDir string) *StoreSet {
	return &StoreSet{
		dataDir: dataDir,
		stores:  make(map[string]*store.Store),
	}
}

func (s *StoreSet) GetOrOpen(appID string) (*store.Store, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.stores[appID]; ok {
		return st, nil
	}
	st, err := store.Open(s.dataDir, appID)
	if err != nil {
		return nil, err
	}
	s.stores[appID] = st
	if s.OnNew != nil {
		s.OnNew(st)
	}
	return st, nil
}

func (s *StoreSet) All() []*store.Store {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*store.Store, 0, len(s.stores))
	for _, st := range s.stores {
		out = append(out, st)
	}
	return out
}

func (s *StoreSet) CloseAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, st := range s.stores {
		_ = st.Close()
	}
	s.stores = nil
}
