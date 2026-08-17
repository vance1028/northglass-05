package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/arcticexpress/coldchain/internal/domain"
)

// ETANotification is a pushed ETA update to the destination-port agent.
type ETANotification struct {
	VoyageID        string   `json:"voyage_id"`
	OriginalETA     string   `json:"original_eta"`
	RevisedETA      string   `json:"revised_eta"`
	CustomsDeadline string   `json:"customs_deadline"`
	BookingIDs      []string `json:"booking_ids"`
	PushedAt        string   `json:"pushed_at"`
}

// Data is the persisted snapshot of all cold-chain state.
type Data struct {
	Voyages          map[string]*domain.Voyage             `json:"voyages"`
	Bookings         map[string]*domain.Booking            `json:"bookings"`
	Waitlist         []*domain.WaitlistEntry               `json:"waitlist"`
	TempSamples      map[string][]domain.TemperatureSample `json:"temp_samples"`
	TempAlerts       map[string]*domain.TempAlert          `json:"temp_alerts"`
	SetTemps         map[string]float64                    `json:"set_temps"`
	ETANotifications []*ETANotification                    `json:"eta_notifications"`
}

// NewData returns an initialized empty snapshot.
func NewData() *Data {
	return &Data{
		Voyages:     make(map[string]*domain.Voyage),
		Bookings:    make(map[string]*domain.Booking),
		TempSamples: make(map[string][]domain.TemperatureSample),
		TempAlerts:  make(map[string]*domain.TempAlert),
		SetTemps:    make(map[string]float64),
	}
}

// Store is a file-backed, in-memory persistence layer. Every successful
// Update is atomically flushed to disk so the service can recover state
// after a crash or restart.
type Store struct {
	mu   sync.RWMutex
	path string
	data *Data
}

// Open loads or creates a store at path. An empty or missing file starts fresh.
func Open(path string) (*Store, error) {
	s := &Store{path: path, data: NewData()}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	b, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read state: %w", err)
	}
	if len(b) == 0 {
		return nil
	}
	var d Data
	if err := json.Unmarshal(b, &d); err != nil {
		return fmt.Errorf("unmarshal state: %w", err)
	}
	if d.Voyages == nil {
		d.Voyages = make(map[string]*domain.Voyage)
	}
	if d.Bookings == nil {
		d.Bookings = make(map[string]*domain.Booking)
	}
	if d.TempSamples == nil {
		d.TempSamples = make(map[string][]domain.TemperatureSample)
	}
	if d.TempAlerts == nil {
		d.TempAlerts = make(map[string]*domain.TempAlert)
	}
	if d.SetTemps == nil {
		d.SetTemps = make(map[string]float64)
	}
	s.data = &d
	return nil
}

// Persist flushes the current state to disk atomically.
func (s *Store) Persist() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.persistLocked()
}

func (s *Store) persistLocked() error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return fmt.Errorf("write tmp: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// View runs fn under a read lock.
func (s *Store) View(fn func(*Data)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.data)
}

// Update runs fn under a write lock and persists on success. If fn returns an
// error the in-memory mutation is rolled back and nothing is written to disk,
// giving callers transactional semantics.
func (s *Store) Update(fn func(*Data) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	backup, err := s.cloneLocked()
	if err != nil {
		return fmt.Errorf("snapshot for rollback: %w", err)
	}
	if err := fn(s.data); err != nil {
		s.data = backup
		return err
	}
	return s.persistLocked()
}

// cloneLocked returns a deep copy of the current data for rollback safety.
func (s *Store) cloneLocked() (*Data, error) {
	b, err := json.Marshal(s.data)
	if err != nil {
		return nil, err
	}
	d := NewData()
	if err := json.Unmarshal(b, d); err != nil {
		return nil, err
	}
	return d, nil
}
