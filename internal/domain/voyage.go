package domain

import (
	"fmt"
	"time"
)

// Route is the shipping lane used by the Arctic Express service.
type Route string

const (
	RouteArctic Route = "arctic"
	RouteSuez   Route = "suez"
)

// Valid reports whether the route is recognized.
func (r Route) Valid() bool {
	return r == RouteArctic || r == RouteSuez
}

// VoyageStatus is the lifecycle state of a voyage.
type VoyageStatus string

const (
	VoyageScheduled VoyageStatus = "scheduled"
	VoyageLoading   VoyageStatus = "loading"
	VoyageDeparted  VoyageStatus = "departed"
	VoyageArrived   VoyageStatus = "arrived"
	VoyageDelayed   VoyageStatus = "delayed"
	VoyageCancelled VoyageStatus = "cancelled"
)

// SlotStatus is the lifecycle state of a bookable slot.
type SlotStatus string

const (
	SlotAvailable SlotStatus = "available"
	SlotLocked    SlotStatus = "locked"
	SlotConfirmed SlotStatus = "confirmed"
	SlotReleased  SlotStatus = "released"
)

// Cabin groups slots that carry one designated cargo type, enforcing
// dangerous-goods segregation between energy storage and power batteries.
type Cabin struct {
	ID        string    `json:"id"`
	CargoType CargoType `json:"cargo_type"`
	DGClass   DGClass   `json:"dg_class"`
	Slots     []*Slot   `json:"slots"`
}

// Slot is a single bookable unit within a cabin.
type Slot struct {
	ID        string     `json:"id"`
	CabinID   string     `json:"cabin_id"`
	DGClass   DGClass    `json:"dg_class"`
	Status    SlotStatus `json:"status"`
	BookingID string     `json:"booking_id"`
}

// Voyage is an Arctic Express sailing between Ningbo-Zhoushan and Rotterdam.
type Voyage struct {
	ID          string            `json:"id"`
	Route       Route             `json:"route"`
	DepartureAt time.Time         `json:"departure_at"`
	ETA         time.Time         `json:"eta"`
	Status      VoyageStatus      `json:"status"`
	Cabins      map[string]*Cabin `json:"cabins"`
	Slots       map[string]*Slot  `json:"slots"`
	Delayed     bool              `json:"delayed"`
	DelayReason string            `json:"delay_reason,omitempty"`
}

// NewVoyage creates a scheduled voyage with no cabins.
func NewVoyage(id string, route Route, departureAt, eta time.Time) (*Voyage, error) {
	if id == "" {
		return nil, fmt.Errorf("voyage id is required")
	}
	if !route.Valid() {
		return nil, fmt.Errorf("invalid route %q", route)
	}
	if eta.Before(departureAt) {
		return nil, fmt.Errorf("eta must not be before departure")
	}
	return &Voyage{
		ID:          id,
		Route:       route,
		DepartureAt: departureAt,
		ETA:         eta,
		Status:      VoyageScheduled,
		Cabins:      make(map[string]*Cabin),
		Slots:       make(map[string]*Slot),
	}, nil
}

// AddCabin adds a cabin designated for a single cargo type.
func (v *Voyage) AddCabin(cabinID string, cargoType CargoType) error {
	if cabinID == "" {
		return fmt.Errorf("cabin id is required")
	}
	if !cargoType.Valid() {
		return fmt.Errorf("invalid cargo type %q", cargoType)
	}
	if _, ok := v.Cabins[cabinID]; ok {
		return fmt.Errorf("cabin %s already exists", cabinID)
	}
	v.Cabins[cabinID] = &Cabin{
		ID:        cabinID,
		CargoType: cargoType,
		DGClass:   cargoType.DGClass(),
		Slots:     []*Slot{},
	}
	return nil
}

// AddSlot adds a slot to a cabin, inheriting the cabin's dangerous-goods class.
func (v *Voyage) AddSlot(slotID, cabinID string) error {
	if slotID == "" {
		return fmt.Errorf("slot id is required")
	}
	cabin, ok := v.Cabins[cabinID]
	if !ok {
		return fmt.Errorf("cabin %s not found", cabinID)
	}
	if _, exists := v.Slots[slotID]; exists {
		return fmt.Errorf("slot %s already exists", slotID)
	}
	slot := &Slot{
		ID:      slotID,
		CabinID: cabinID,
		DGClass: cabin.DGClass,
		Status:  SlotAvailable,
	}
	cabin.Slots = append(cabin.Slots, slot)
	v.Slots[slotID] = slot
	return nil
}

// LockSlot reserves a slot for a booking.
func (v *Voyage) LockSlot(slotID, bookingID string) error {
	slot, ok := v.Slots[slotID]
	if !ok {
		return fmt.Errorf("slot %s not found", slotID)
	}
	if slot.Status != SlotAvailable {
		return fmt.Errorf("slot %s is %s, not available", slotID, slot.Status)
	}
	slot.Status = SlotLocked
	slot.BookingID = bookingID
	return nil
}

// ConfirmSlot marks a locked slot as confirmed after the deposit is paid.
func (v *Voyage) ConfirmSlot(slotID string) error {
	slot, ok := v.Slots[slotID]
	if !ok {
		return fmt.Errorf("slot %s not found", slotID)
	}
	if slot.Status != SlotLocked {
		return fmt.Errorf("slot %s is %s, cannot confirm", slotID, slot.Status)
	}
	slot.Status = SlotConfirmed
	return nil
}

// ReleaseSlot frees a slot so it can be offered to waitlisted cargo owners.
func (v *Voyage) ReleaseSlot(slotID string) error {
	slot, ok := v.Slots[slotID]
	if !ok {
		return fmt.Errorf("slot %s not found", slotID)
	}
	if slot.Status == SlotAvailable || slot.Status == SlotReleased {
		return fmt.Errorf("slot %s already %s", slotID, slot.Status)
	}
	slot.Status = SlotReleased
	slot.BookingID = ""
	return nil
}

// MakeAvailable resets a released slot back to the available pool.
func (v *Voyage) MakeAvailable(slotID string) error {
	slot, ok := v.Slots[slotID]
	if !ok {
		return fmt.Errorf("slot %s not found", slotID)
	}
	if slot.Status != SlotReleased {
		return fmt.Errorf("slot %s is %s, cannot make available", slotID, slot.Status)
	}
	slot.Status = SlotAvailable
	return nil
}

// AvailableSlotForCargo returns the first available slot whose cabin
// matches the requested cargo type, or nil if none exists.
func (v *Voyage) AvailableSlotForCargo(cargoType CargoType) *Slot {
	for _, cabin := range v.Cabins {
		if cabin.CargoType != cargoType {
			continue
		}
		for _, slot := range cabin.Slots {
			if slot.Status == SlotAvailable {
				return slot
			}
		}
	}
	return nil
}

// MarkDelayed flags the voyage as delayed and records the reason.
func (v *Voyage) MarkDelayed(reason string) {
	v.Delayed = true
	v.DelayReason = reason
	if v.Status == VoyageScheduled {
		v.Status = VoyageDelayed
	}
}

// WithinReassignmentWindow reports whether the current time is within
// the 72-hour reassignment horizon before departure.
func (v *Voyage) WithinReassignmentWindow(now time.Time) bool {
	return now.Sub(v.DepartureAt) >= -ReassignmentLeadTime
}
