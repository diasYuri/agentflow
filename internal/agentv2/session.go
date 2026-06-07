package agentv2

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

type SessionStore interface {
	Get(id string) (*Session, bool)
	Save(session Session)
	Delete(id string)
}

type MemorySessionStore struct {
	mu       sync.RWMutex
	sessions map[string]Session
}

func NewMemorySessionStore() *MemorySessionStore {
	return &MemorySessionStore{sessions: map[string]Session{}}
}

func (s *MemorySessionStore) Get(id string) (*Session, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	session, ok := s.sessions[id]
	if !ok {
		return nil, false
	}
	copy := session
	if copy.Metadata != nil {
		copy.Metadata = cloneAnyMap(copy.Metadata)
	}
	return &copy, true
}

func (s *MemorySessionStore) Save(session Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if session.Metadata != nil {
		session.Metadata = cloneAnyMap(session.Metadata)
	}
	s.sessions[session.ID] = session
}

func (s *MemorySessionStore) Delete(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, id)
}

func NewSession(provider string) Session {
	now := time.Now().UTC()
	return Session{
		ID:        randomID(),
		Provider:  provider,
		CreatedAt: now,
		UpdatedAt: now,
	}
}

func randomID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return hex.EncodeToString(buf[:])
	}
	return hex.EncodeToString([]byte(time.Now().UTC().Format("20060102150405.000000000")))
}

func cloneAnyMap(input map[string]any) map[string]any {
	if input == nil {
		return nil
	}
	out := make(map[string]any, len(input))
	for key, value := range input {
		out[key] = value
	}
	return out
}
