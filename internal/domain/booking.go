package domain

import (
	"errors"
	"fmt"
	"time"
)

// Time windows and thresholds governing the cold-chain workflow.
const (
	// DepositWindow is the maximum time after locking to pay the deposit.
	DepositWindow = 24 * time.Hour
	// PreCoolingLeadTime is how far before departure pre-cooling must finish.
	PreCoolingLeadTime = 48 * time.Hour
	// ReassignmentLeadTime is the delay-triggered reassignment horizon.
	ReassignmentLeadTime = 72 * time.Hour
	// CustomsWindow is the maximum time after unloading for customs pickup.
	CustomsWindow = 24 * time.Hour
)

// Sentinel errors for booking state transitions.
var (
	ErrDepositWindowExpired     = errors.New("deposit window expired")
	ErrPreCoolingTooLate        = errors.New("pre-cooling deadline passed")
	ErrNotTemperatureControlled = errors.New("cargo does not require temperature control")
)

// BookingStatus is the lifecycle state of a booking.
type BookingStatus string

const (
	BookingLocked     BookingStatus = "locked"
	BookingConfirmed  BookingStatus = "confirmed"
	BookingReleased   BookingStatus = "released"
	BookingReassigned BookingStatus = "reassigned"
)

// Booking is a cargo owner's reservation on a slot.
type Booking struct {
	ID                  string        `json:"id"`
	VoyageID            string        `json:"voyage_id"`
	SlotID              string        `json:"slot_id"`
	CabinID             string        `json:"cabin_id"`
	CargoOwnerID        string        `json:"cargo_owner_id"`
	CargoType           CargoType     `json:"cargo_type"`
	LockedAt            time.Time     `json:"locked_at"`
	DepositPaidAt       *time.Time    `json:"deposit_paid_at,omitempty"`
	ConfirmedAt         *time.Time    `json:"confirmed_at,omitempty"`
	ReleasedAt          *time.Time    `json:"released_at,omitempty"`
	ReassignedAt        *time.Time    `json:"reassigned_at,omitempty"`
	ReassignedToVoyage  string        `json:"reassigned_to_voyage,omitempty"`
	Status              BookingStatus `json:"status"`
	PreCoolingDone      bool          `json:"pre_cooling_done"`
	PreCoolingAt        *time.Time    `json:"pre_cooling_at,omitempty"`
	TempCurveUploaded   bool          `json:"temp_curve_uploaded"`
	TempCurveUploadedAt *time.Time    `json:"temp_curve_uploaded_at,omitempty"`
}

// NewBooking creates a booking in the locked state.
func NewBooking(id, voyageID, slotID, cabinID, ownerID string, cargoType CargoType, now time.Time) (*Booking, error) {
	if id == "" {
		return nil, fmt.Errorf("booking id is required")
	}
	if !cargoType.Valid() {
		return nil, fmt.Errorf("invalid cargo type %q", cargoType)
	}
	return &Booking{
		ID:           id,
		VoyageID:     voyageID,
		SlotID:       slotID,
		CabinID:      cabinID,
		CargoOwnerID: ownerID,
		CargoType:    cargoType,
		LockedAt:     now,
		Status:       BookingLocked,
	}, nil
}

// PayDeposit records the deposit and confirms the booking.
func (b *Booking) PayDeposit(now time.Time) error {
	if b.Status == BookingConfirmed {
		return nil // idempotent: deposit already paid
	}
	if b.Status != BookingLocked {
		return fmt.Errorf("cannot pay deposit for booking in status %s", b.Status)
	}
	if now.Sub(b.LockedAt) > DepositWindow {
		return ErrDepositWindowExpired
	}
	b.DepositPaidAt = &now
	b.ConfirmedAt = &now
	b.Status = BookingConfirmed
	return nil
}

// Release frees the booking because the deposit window elapsed.
func (b *Booking) Release(now time.Time) error {
	if b.Status == BookingReleased {
		return nil // idempotent
	}
	if b.Status != BookingLocked {
		return fmt.Errorf("cannot release booking in status %s", b.Status)
	}
	b.ReleasedAt = &now
	b.Status = BookingReleased
	return nil
}

// IsDepositOverdue reports whether the deposit window has elapsed.
func (b *Booking) IsDepositOverdue(now time.Time) bool {
	if b.Status != BookingLocked {
		return false
	}
	return now.Sub(b.LockedAt) >= DepositWindow
}

// CompletePreCooling records pre-cooling completion for temperature cargo.
// It must be finished at least PreCoolingLeadTime before departure.
func (b *Booking) CompletePreCooling(now, departureAt time.Time) error {
	if b.PreCoolingDone {
		return nil // idempotent
	}
	if b.Status != BookingConfirmed {
		return fmt.Errorf("pre-cooling requires confirmed booking, got %s", b.Status)
	}
	if !b.CargoType.RequiresTemperatureControl() {
		return ErrNotTemperatureControlled
	}
	if departureAt.Sub(now) < PreCoolingLeadTime {
		return ErrPreCoolingTooLate
	}
	b.PreCoolingDone = true
	b.PreCoolingAt = &now
	return nil
}

// UploadTempCurve records the full-journey temperature curve upload.
func (b *Booking) UploadTempCurve(now time.Time) error {
	if b.TempCurveUploaded {
		return nil // idempotent
	}
	if b.Status != BookingConfirmed {
		return fmt.Errorf("cannot upload temperature curve for booking in status %s", b.Status)
	}
	b.TempCurveUploaded = true
	b.TempCurveUploadedAt = &now
	return nil
}

// PreCoolingCompliant reports whether temperature obligations are met.
func (b *Booking) PreCoolingCompliant() bool {
	if !b.CargoType.RequiresTemperatureControl() {
		return true
	}
	return b.PreCoolingDone && b.TempCurveUploaded
}

// Reassign moves the booking to another voyage due to a delay.
func (b *Booking) Reassign(now time.Time, newVoyageID string) error {
	if b.Status == BookingReassigned {
		return nil // idempotent
	}
	if b.Status != BookingConfirmed {
		return fmt.Errorf("cannot reassign booking in status %s", b.Status)
	}
	b.ReassignedAt = &now
	b.ReassignedToVoyage = newVoyageID
	b.Status = BookingReassigned
	return nil
}

// WaitlistEntry is a cargo owner waiting for a released slot, ordered by deposit.
type WaitlistEntry struct {
	ID           string    `json:"id"`
	VoyageID     string    `json:"voyage_id"`
	CargoOwnerID string    `json:"cargo_owner_id"`
	CargoType    CargoType `json:"cargo_type"`
	DepositAt    time.Time `json:"deposit_at"`
	AssignedSlot string    `json:"assigned_slot,omitempty"`
	Fulfilled    bool      `json:"fulfilled"`
}
