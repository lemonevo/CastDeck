package state

import "sync"

// TransportState represents standard UPnP AVTransport states.
type TransportState string

const (
	StateStopped        TransportState = "STOPPED"
	StatePlaying        TransportState = "PLAYING"
	StatePausedPlayback TransportState = "PAUSED_PLAYBACK"
	StateNoMediaPresent TransportState = "NO_MEDIA_PRESENT"
)

// Snapshot is an immutable view of current playback state.
type Snapshot struct {
	Title           string         `json:"title"`
	URL             string         `json:"url"`
	Position        string         `json:"position"`
	Duration        string         `json:"duration"`
	Volume          int            `json:"volume"`
	Mute            bool           `json:"mute"`
	Speed           string         `json:"speed"`
	DisplaySubtitle bool           `json:"display_subtitle"`
	TransportState  TransportState `json:"state"`
	TransportStatus string         `json:"status"`
}

// Store provides thread-safe playback state tracking for protocols and renderers.
type Store struct {
	mu       sync.RWMutex
	current  Snapshot
	watchers []func(Snapshot)
}

// NewStore creates a state store initialized to STOPPED.
func NewStore(defaultVolume int) *Store {
	if defaultVolume < 0 || defaultVolume > 100 {
		defaultVolume = 80
	}
	return &Store{
		current: Snapshot{
			Position:        "00:00:00",
			Duration:        "00:00:00",
			Volume:          defaultVolume,
			Speed:           "1",
			DisplaySubtitle: true,
			TransportState:  StateStopped,
			TransportStatus: "OK",
		},
	}
}

// Snapshot returns a copy of the current playback state.
func (s *Store) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

// Update mutates the playback state atomically and notifies registered watchers.
func (s *Store) Update(fn func(*Snapshot)) Snapshot {
	s.mu.Lock()
	fn(&s.current)
	snap := s.current
	watchers := append([]func(Snapshot){}, s.watchers...)
	s.mu.Unlock()

	for _, w := range watchers {
		w(snap)
	}
	return snap
}

// Subscribe registers a callback invoked on every state change.
func (s *Store) Subscribe(fn func(Snapshot)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchers = append(s.watchers, fn)
}
