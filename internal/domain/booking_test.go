package domain

import (
	"testing"
	"time"
)

func TestPayDeposit_ConfirmsBooking(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	b, err := NewBooking("b1", "v1", "s1", "c1", "owner1", CargoEnergyStorage, now)
	if err != nil {
		t.Fatalf("new booking: %v", err)
	}
	if err := b.PayDeposit(now.Add(1 * time.Hour)); err != nil {
		t.Fatalf("pay deposit: %v", err)
	}
	if b.Status != BookingConfirmed {
		t.Fatalf("status = %s, want confirmed", b.Status)
	}
	if b.DepositPaidAt == nil || b.ConfirmedAt == nil {
		t.Fatal("deposit/confirmed timestamps not set")
	}
}

func TestPayDeposit_AfterWindowExpired_ReturnsError(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	b, _ := NewBooking("b1", "v1", "s1", "c1", "owner1", CargoEnergyStorage, now)
	err := b.PayDeposit(now.Add(DepositWindow + time.Minute))
	if err != ErrDepositWindowExpired {
		t.Fatalf("err = %v, want ErrDepositWindowExpired", err)
	}
	if b.Status != BookingLocked {
		t.Fatalf("status = %s, want locked after failed deposit", b.Status)
	}
}

func TestPayDeposit_Idempotent(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	b, _ := NewBooking("b1", "v1", "s1", "c1", "owner1", CargoEnergyStorage, now)
	if err := b.PayDeposit(now.Add(1 * time.Hour)); err != nil {
		t.Fatalf("first pay: %v", err)
	}
	first := *b.ConfirmedAt
	if err := b.PayDeposit(now.Add(2 * time.Hour)); err != nil {
		t.Fatalf("idempotent pay: %v", err)
	}
	if !b.ConfirmedAt.Equal(first) {
		t.Fatal("confirmed_at changed on idempotent call")
	}
}

func TestRelease_OnlyFromLocked(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	b, _ := NewBooking("b1", "v1", "s1", "c1", "owner1", CargoEnergyStorage, now)
	if err := b.PayDeposit(now.Add(1 * time.Hour)); err != nil {
		t.Fatalf("pay: %v", err)
	}
	if err := b.Release(now.Add(2 * time.Hour)); err == nil {
		t.Fatal("expected error releasing confirmed booking")
	}
	if err := b.Release(now.Add(2 * time.Hour)); err == nil {
		t.Fatal("expected error releasing confirmed booking")
	}
}

func TestCompletePreCooling_RequiresConfirmed(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	departure := now.Add(72 * time.Hour)
	b, _ := NewBooking("b1", "v1", "s1", "c1", "owner1", CargoEnergyStorage, now)
	if err := b.CompletePreCooling(now, departure); err == nil {
		t.Fatal("expected error pre-cooling a locked booking")
	}
}

func TestCompletePreCooling_TooLate(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	departure := now.Add(24 * time.Hour) // less than 48h lead time
	b, _ := NewBooking("b1", "v1", "s1", "c1", "owner1", CargoEnergyStorage, now)
	if err := b.PayDeposit(now.Add(1 * time.Hour)); err != nil {
		t.Fatalf("pay: %v", err)
	}
	if err := b.CompletePreCooling(now.Add(2*time.Hour), departure); err != ErrPreCoolingTooLate {
		t.Fatalf("err = %v, want ErrPreCoolingTooLate", err)
	}
}

func TestReassign_FromConfirmed(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	b, _ := NewBooking("b1", "v1", "s1", "c1", "owner1", CargoEnergyStorage, now)
	if err := b.PayDeposit(now.Add(1 * time.Hour)); err != nil {
		t.Fatalf("pay: %v", err)
	}
	if err := b.Reassign(now.Add(2*time.Hour), "v2"); err != nil {
		t.Fatalf("reassign: %v", err)
	}
	if b.Status != BookingReassigned || b.ReassignedToVoyage != "v2" {
		t.Fatalf("unexpected state: status=%s to=%s", b.Status, b.ReassignedToVoyage)
	}
}
