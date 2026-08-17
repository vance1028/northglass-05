package app

import (
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/arcticexpress/coldchain/internal/domain"
	"github.com/arcticexpress/coldchain/internal/store"
)

// Notifier delivers operational notifications to the parties in the workflow.
type Notifier interface {
	NotifyCaptain(voyageID, message string)
	NotifyCargoOwner(ownerID, message string)
	NotifyDestinationAgent(voyageID string, revisedETA, customsDeadline time.Time, bookingIDs []string)
}

// AgentNotif records a destination-agent ETA push, used by tests and logs.
type AgentNotif struct {
	VoyageID        string
	RevisedETA      time.Time
	CustomsDeadline time.Time
	BookingIDs      []string
}

// LogNotifier records notifications in memory. It is the default implementation
// and doubles as a verification sink in tests.
type LogNotifier struct {
	mu      sync.Mutex
	Captain []string
	Owners  []string
	Agents  []AgentNotif
}

// NewLogNotifier returns an empty log notifier.
func NewLogNotifier() *LogNotifier { return &LogNotifier{} }

// NotifyCaptain records a captain alert.
func (n *LogNotifier) NotifyCaptain(voyageID, message string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Captain = append(n.Captain, fmt.Sprintf("%s: %s", voyageID, message))
}

// NotifyCargoOwner records a cargo-owner alert.
func (n *LogNotifier) NotifyCargoOwner(ownerID, message string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Owners = append(n.Owners, fmt.Sprintf("%s: %s", ownerID, message))
}

// NotifyDestinationAgent records an ETA push to the destination port.
func (n *LogNotifier) NotifyDestinationAgent(voyageID string, revisedETA, customsDeadline time.Time, bookingIDs []string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.Agents = append(n.Agents, AgentNotif{
		VoyageID:        voyageID,
		RevisedETA:      revisedETA,
		CustomsDeadline: customsDeadline,
		BookingIDs:      append([]string(nil), bookingIDs...),
	})
}

// Service orchestrates the cold-chain slot-coordination workflow. It owns the
// in-memory temperature monitor, serializes competing slot allocations, and
// keeps the persistent store in sync so state survives restarts.
type Service struct {
	store    *store.Store
	monitor  *domain.TemperatureMonitor
	notifier Notifier
	mu       sync.Mutex
	clock    func() time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithClock overrides the service clock (used by tests).
func WithClock(clock func() time.Time) Option {
	return func(s *Service) { s.clock = clock }
}

// WithNotifier overrides the notifier.
func WithNotifier(n Notifier) Option {
	return func(s *Service) { s.notifier = n }
}

// New creates a Service and rebuilds the in-memory monitor from the store so
// monitoring resumes after a restart.
func New(st *store.Store, opts ...Option) *Service {
	s := &Service{
		store:    st,
		monitor:  domain.NewTemperatureMonitor(),
		notifier: NewLogNotifier(),
		clock:    time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	s.rebuildMonitor()
	return s
}

// Notifier returns the configured notifier.
func (s *Service) Notifier() Notifier { return s.notifier }

func (s *Service) now() time.Time { return s.clock() }

func (s *Service) rebuildMonitor() {
	s.store.View(func(d *store.Data) {
		s.monitor.Rebuild(d.TempSamples, d.TempAlerts, d.SetTemps)
	})
}

// --- Voyage management ---

// CreateVoyage creates a new scheduled voyage.
func (s *Service) CreateVoyage(id string, route domain.Route, departureAt, eta time.Time) error {
	return s.store.Update(func(d *store.Data) error {
		if _, ok := d.Voyages[id]; ok {
			return fmt.Errorf("voyage %s already exists", id)
		}
		v, err := domain.NewVoyage(id, route, departureAt, eta)
		if err != nil {
			return err
		}
		d.Voyages[id] = v
		return nil
	})
}

// AddCabin adds a cabin designated for a cargo type to a voyage.
func (s *Service) AddCabin(voyageID, cabinID string, cargoType domain.CargoType) error {
	return s.store.Update(func(d *store.Data) error {
		v, ok := d.Voyages[voyageID]
		if !ok {
			return fmt.Errorf("voyage %s not found", voyageID)
		}
		return v.AddCabin(cabinID, cargoType)
	})
}

// AddSlot adds a slot to a cabin.
func (s *Service) AddSlot(voyageID, slotID, cabinID string) error {
	return s.store.Update(func(d *store.Data) error {
		v, ok := d.Voyages[voyageID]
		if !ok {
			return fmt.Errorf("voyage %s not found", voyageID)
		}
		return v.AddSlot(slotID, cabinID)
	})
}

// GetVoyage returns a deep copy of a voyage (safe to serialize outside the lock).
func (s *Service) GetVoyage(id string) (*domain.Voyage, error) {
	var raw []byte
	var found bool
	s.store.View(func(d *store.Data) {
		if v, ok := d.Voyages[id]; ok {
			raw, _ = json.Marshal(v)
			found = true
		}
	})
	if !found {
		return nil, fmt.Errorf("voyage %s not found", id)
	}
	var v domain.Voyage
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// ListVoyages returns deep copies of all voyages.
func (s *Service) ListVoyages() ([]*domain.Voyage, error) {
	var raws [][]byte
	s.store.View(func(d *store.Data) {
		for _, v := range d.Voyages {
			b, _ := json.Marshal(v)
			raws = append(raws, b)
		}
	})
	out := make([]*domain.Voyage, 0, len(raws))
	for _, raw := range raws {
		var v domain.Voyage
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, err
		}
		out = append(out, &v)
	}
	return out, nil
}

// --- Booking & slot allocation ---

// LockSlot creates a booking and locks an available slot whose cabin matches
// the cargo type, enforcing dangerous-goods segregation.
func (s *Service) LockSlot(bookingID, voyageID, ownerID string, cargoType domain.CargoType) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.store.Update(func(d *store.Data) error {
		v, ok := d.Voyages[voyageID]
		if !ok {
			return fmt.Errorf("voyage %s not found", voyageID)
		}
		if _, exists := d.Bookings[bookingID]; exists {
			return fmt.Errorf("booking %s already exists", bookingID)
		}
		slot := v.AvailableSlotForCargo(cargoType)
		if slot == nil {
			return fmt.Errorf("no available slot for cargo type %s on voyage %s", cargoType, voyageID)
		}
		cabin := v.Cabins[slot.CabinID]
		booking, err := domain.NewBooking(bookingID, voyageID, slot.ID, cabin.ID, ownerID, cargoType, s.now())
		if err != nil {
			return err
		}
		if err := v.LockSlot(slot.ID, bookingID); err != nil {
			return err
		}
		d.Bookings[bookingID] = booking
		return nil
	})
}

// PayDeposit pays the deposit for a booking and confirms its slot. Idempotent.
func (s *Service) PayDeposit(bookingID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.store.Update(func(d *store.Data) error {
		b, ok := d.Bookings[bookingID]
		if !ok {
			return fmt.Errorf("booking %s not found", bookingID)
		}
		alreadyConfirmed := b.Status == domain.BookingConfirmed
		now := s.now()
		if err := b.PayDeposit(now); err != nil {
			return err
		}
		// Skip slot confirmation on an idempotent re-pay.
		if alreadyConfirmed {
			return nil
		}
		v := d.Voyages[b.VoyageID]
		if v == nil {
			return fmt.Errorf("voyage %s not found", b.VoyageID)
		}
		return v.ConfirmSlot(b.SlotID)
	})
}

// GetBooking returns a value copy of a booking.
func (s *Service) GetBooking(id string) (domain.Booking, error) {
	var b domain.Booking
	var found bool
	s.store.View(func(d *store.Data) {
		if bb, ok := d.Bookings[id]; ok {
			b = *bb
			found = true
		}
	})
	if !found {
		return domain.Booking{}, fmt.Errorf("booking %s not found", id)
	}
	return b, nil
}

// ListBookings returns value copies of all bookings.
func (s *Service) ListBookings() []domain.Booking {
	var out []domain.Booking
	s.store.View(func(d *store.Data) {
		for _, b := range d.Bookings {
			out = append(out, *b)
		}
	})
	return out
}

// --- Waitlist ---

// JoinWaitlist adds a cargo owner to a voyage's waitlist. The deposit arrival
// time is recorded and used to order fulfilment. Idempotent by entry ID.
func (s *Service) JoinWaitlist(entryID, voyageID, ownerID string, cargoType domain.CargoType) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.store.Update(func(d *store.Data) error {
		if _, ok := d.Voyages[voyageID]; !ok {
			return fmt.Errorf("voyage %s not found", voyageID)
		}
		for _, e := range d.Waitlist {
			if e.ID == entryID {
				return nil // idempotent
			}
		}
		d.Waitlist = append(d.Waitlist, &domain.WaitlistEntry{
			ID:           entryID,
			VoyageID:     voyageID,
			CargoOwnerID: ownerID,
			CargoType:    cargoType,
			DepositAt:    s.now(),
		})
		return nil
	})
}

// ReleaseOverdueBookings releases bookings whose deposit window has elapsed and
// then fulfils as many waitlisted cargo owners as possible, ordered by deposit
// arrival time. Returns the number of bookings released.
func (s *Service) ReleaseOverdueBookings() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	released := 0
	err := s.store.Update(func(d *store.Data) error {
		for _, b := range d.Bookings {
			if !b.IsDepositOverdue(now) {
				continue
			}
			v := d.Voyages[b.VoyageID]
			if v == nil {
				continue
			}
			if err := b.Release(now); err != nil {
				continue
			}
			if err := v.ReleaseSlot(b.SlotID); err == nil {
				_ = v.MakeAvailable(b.SlotID)
			}
			released++
		}
		fulfilWaitlistLocked(d, now)
		return nil
	})
	return released, err
}

// fulfilWaitlistLocked assigns available slots to waitlisted cargo owners,
// earliest deposit first. Multiple concurrent contenders are therefore ordered
// strictly by deposit arrival time.
func fulfilWaitlistLocked(d *store.Data, now time.Time) {
	pending := make([]*domain.WaitlistEntry, 0, len(d.Waitlist))
	for _, e := range d.Waitlist {
		if !e.Fulfilled {
			pending = append(pending, e)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		return pending[i].DepositAt.Before(pending[j].DepositAt)
	})
	for _, e := range pending {
		v := d.Voyages[e.VoyageID]
		if v == nil {
			continue
		}
		slot := v.AvailableSlotForCargo(e.CargoType)
		if slot == nil {
			continue
		}
		bookingID := "wl-" + e.ID
		if _, exists := d.Bookings[bookingID]; exists {
			continue
		}
		cabin := v.Cabins[slot.CabinID]
		b, err := domain.NewBooking(bookingID, v.ID, slot.ID, cabin.ID, e.CargoOwnerID, e.CargoType, e.DepositAt)
		if err != nil {
			continue
		}
		// The waitlist deposit was paid at join time, so confirm immediately.
		if err := b.PayDeposit(e.DepositAt); err != nil {
			continue
		}
		if err := v.LockSlot(slot.ID, bookingID); err != nil {
			continue
		}
		if err := v.ConfirmSlot(slot.ID); err != nil {
			continue
		}
		d.Bookings[bookingID] = b
		e.Fulfilled = true
		e.AssignedSlot = slot.ID
	}
}

// --- Pre-cooling & temperature curve ---

// CompletePreCooling records pre-cooling completion for a temperature booking.
func (s *Service) CompletePreCooling(bookingID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.store.Update(func(d *store.Data) error {
		b, ok := d.Bookings[bookingID]
		if !ok {
			return fmt.Errorf("booking %s not found", bookingID)
		}
		v := d.Voyages[b.VoyageID]
		if v == nil {
			return fmt.Errorf("voyage %s not found", b.VoyageID)
		}
		return b.CompletePreCooling(s.now(), v.DepartureAt)
	})
}

// UploadTempCurve records the full-journey temperature curve upload.
func (s *Service) UploadTempCurve(bookingID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.store.Update(func(d *store.Data) error {
		b, ok := d.Bookings[bookingID]
		if !ok {
			return fmt.Errorf("booking %s not found", bookingID)
		}
		return b.UploadTempCurve(s.now())
	})
}

// CheckPreCoolingCompliance returns the IDs of temperature bookings that are
// non-compliant within the 48-hour pre-departure lead time.
func (s *Service) CheckPreCoolingCompliance() []string {
	now := s.now()
	var nonCompliant []string
	s.store.View(func(d *store.Data) {
		for _, b := range d.Bookings {
			if b.Status != domain.BookingConfirmed {
				continue
			}
			if !b.CargoType.RequiresTemperatureControl() {
				continue
			}
			if b.PreCoolingCompliant() {
				continue
			}
			v := d.Voyages[b.VoyageID]
			if v == nil {
				continue
			}
			if v.DepartureAt.Sub(now) < domain.PreCoolingLeadTime {
				nonCompliant = append(nonCompliant, b.ID)
			}
		}
	})
	return nonCompliant
}

// --- Temperature monitoring ---

// RecordTemperatureSample ingests a reading, evaluates it, raises a bidirectional
// alert on sustained deviation, and engages the backup unit which backfills
// missing records. The sample and any backfill are persisted.
func (s *Service) RecordTemperatureSample(sample domain.TemperatureSample) (*domain.TempAlert, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if sample.SetTempC != 0 {
		s.monitor.SetTemperature(sample.SlotID, sample.SetTempC)
	}
	alert, backfill := s.monitor.RecordSample(sample)

	var ownerID, voyageID string
	err := s.store.Update(func(d *store.Data) error {
		d.TempSamples[sample.SlotID] = append(d.TempSamples[sample.SlotID], sample)
		for _, bs := range backfill {
			d.TempSamples[bs.SlotID] = append(d.TempSamples[bs.SlotID], bs)
		}
		if sample.SetTempC != 0 {
			d.SetTemps[sample.SlotID] = sample.SetTempC
		}
		if alert != nil {
			d.TempAlerts[sample.SlotID] = alert
			for _, b := range d.Bookings {
				if b.SlotID == sample.SlotID && (b.Status == domain.BookingConfirmed || b.Status == domain.BookingReassigned) {
					alert.BookingID = b.ID
					ownerID = b.CargoOwnerID
					voyageID = b.VoyageID
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if alert != nil {
		msg := fmt.Sprintf("temperature alert on slot %s: deviation %.1f°C, backup engaged", sample.SlotID, alert.MaxDeviation)
		if voyageID != "" {
			s.notifier.NotifyCaptain(voyageID, msg)
		}
		if ownerID != "" {
			s.notifier.NotifyCargoOwner(ownerID, msg)
		}
	}
	return alert, nil
}

// GetAlerts returns the alerts recorded for a slot.
func (s *Service) GetAlerts(slotID string) []*domain.TempAlert {
	return s.monitor.AlertsForSlot(slotID)
}

// --- Delay & reassignment ---

// ReportDelay marks a voyage as delayed.
func (s *Service) ReportDelay(voyageID, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.store.Update(func(d *store.Data) error {
		v, ok := d.Voyages[voyageID]
		if !ok {
			return fmt.Errorf("voyage %s not found", voyageID)
		}
		v.MarkDelayed(reason)
		return nil
	})
}

// ReassignDelayedBookings reassigns confirmed bookings on delayed voyages that
// are within the 72-hour reassignment window to the next available voyage
// (preferring the next Arctic sailing, falling back to the Suez route). It
// pushes the revised ETA and customs deadline to the destination-port agent.
// Returns the number of bookings reassigned.
func (s *Service) ReassignDelayedBookings() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	reassigned := 0
	type pending struct {
		voyageID string
		eta      time.Time
		deadline time.Time
		bookings []string
	}
	var notifications []pending

	err := s.store.Update(func(d *store.Data) error {
		for _, v := range d.Voyages {
			if !v.Delayed {
				continue
			}
			if !v.WithinReassignmentWindow(now) {
				continue
			}
			target := findReassignmentTarget(d, v, now)
			if target == nil {
				continue
			}
			var moved []string
			for _, b := range d.Bookings {
				if b.VoyageID != v.ID || b.Status != domain.BookingConfirmed {
					continue
				}
				slot := target.AvailableSlotForCargo(b.CargoType)
				if slot == nil {
					continue
				}
				cabin := target.Cabins[slot.CabinID]
				if err := b.Reassign(now, target.ID); err != nil {
					continue
				}
				_ = v.ReleaseSlot(b.SlotID)
				_ = v.MakeAvailable(b.SlotID)
				if err := target.LockSlot(slot.ID, b.ID); err != nil {
					continue
				}
				_ = target.ConfirmSlot(slot.ID)
				b.VoyageID = target.ID
				b.SlotID = slot.ID
				b.CabinID = cabin.ID
				moved = append(moved, b.ID)
				reassigned++
			}
			if len(moved) > 0 {
				notifications = append(notifications, pending{
					voyageID: target.ID,
					eta:      target.ETA,
					deadline: target.ETA.Add(domain.CustomsWindow),
					bookings: moved,
				})
			}
		}
		return nil
	})
	if err != nil {
		return reassigned, err
	}

	for _, n := range notifications {
		s.notifier.NotifyDestinationAgent(n.voyageID, n.eta, n.deadline, n.bookings)
		s.recordETANotification(n.voyageID, n.eta, n.deadline, n.bookings, now)
	}
	return reassigned, nil
}

func (s *Service) recordETANotification(voyageID string, eta, deadline time.Time, bookingIDs []string, now time.Time) {
	_ = s.store.Update(func(d *store.Data) error {
		d.ETANotifications = append(d.ETANotifications, &store.ETANotification{
			VoyageID:        voyageID,
			RevisedETA:      eta.Format(time.RFC3339),
			CustomsDeadline: deadline.Format(time.RFC3339),
			BookingIDs:      append([]string(nil), bookingIDs...),
			PushedAt:        now.Format(time.RFC3339),
		})
		return nil
	})
}

// GetVoyageETA returns the voyage ETA and the customs pickup deadline.
func (s *Service) GetVoyageETA(voyageID string) (eta time.Time, customsDeadline time.Time, err error) {
	s.store.View(func(d *store.Data) {
		if v, ok := d.Voyages[voyageID]; ok {
			eta = v.ETA
			customsDeadline = v.ETA.Add(domain.CustomsWindow)
		}
	})
	if eta.IsZero() {
		return time.Time{}, time.Time{}, fmt.Errorf("voyage %s not found", voyageID)
	}
	return eta, customsDeadline, nil
}

// findReassignmentTarget prefers the next Arctic voyage departing after the
// delayed one, otherwise falls back to a Suez-route sailing.
func findReassignmentTarget(d *store.Data, delayed *domain.Voyage, now time.Time) *domain.Voyage {
	var nextArctic, suez *domain.Voyage
	for _, v := range d.Voyages {
		if v.ID == delayed.ID || v.Status == domain.VoyageCancelled || v.DepartureAt.Before(now) {
			continue
		}
		if v.Route == domain.RouteArctic && v.DepartureAt.After(delayed.DepartureAt) {
			if nextArctic == nil || v.DepartureAt.Before(nextArctic.DepartureAt) {
				nextArctic = v
			}
		}
		if v.Route == domain.RouteSuez {
			if suez == nil || v.DepartureAt.Before(suez.DepartureAt) {
				suez = v
			}
		}
	}
	if nextArctic != nil {
		return nextArctic
	}
	return suez
}
