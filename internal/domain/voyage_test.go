package domain

import (
	"testing"
	"time"
)

func TestNewVoyage_InvalidRoute(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	_, err := NewVoyage("v1", "bogus", now, now.Add(24*time.Hour))
	if err == nil {
		t.Fatal("expected error for invalid route")
	}
}

func TestNewVoyage_ETABeforeDeparture(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	_, err := NewVoyage("v1", RouteArctic, now.Add(24*time.Hour), now)
	if err == nil {
		t.Fatal("expected error when eta precedes departure")
	}
}

func TestVoyage_SlotLifecycle(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	v, _ := NewVoyage("v1", RouteArctic, now, now.Add(24*time.Hour))
	if err := v.AddCabin("c1", CargoEnergyStorage); err != nil {
		t.Fatalf("add cabin: %v", err)
	}
	if err := v.AddSlot("s1", "c1"); err != nil {
		t.Fatalf("add slot: %v", err)
	}
	if got := v.Slots["s1"].DGClass; got != DGClassLithium {
		t.Fatalf("slot dg class = %s, want 9", got)
	}
	if err := v.LockSlot("s1", "b1"); err != nil {
		t.Fatalf("lock: %v", err)
	}
	if err := v.ConfirmSlot("s1"); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if err := v.ReleaseSlot("s1"); err != nil {
		t.Fatalf("release: %v", err)
	}
	if err := v.MakeAvailable("s1"); err != nil {
		t.Fatalf("make available: %v", err)
	}
	if v.Slots["s1"].Status != SlotAvailable {
		t.Fatalf("status = %s, want available", v.Slots["s1"].Status)
	}
}

func TestVoyage_LockSlot_NotAvailable(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	v, _ := NewVoyage("v1", RouteArctic, now, now.Add(24*time.Hour))
	v.AddCabin("c1", CargoEnergyStorage)
	v.AddSlot("s1", "c1")
	if err := v.LockSlot("s1", "b1"); err != nil {
		t.Fatalf("first lock: %v", err)
	}
	if err := v.LockSlot("s1", "b2"); err == nil {
		t.Fatal("expected error locking already-locked slot")
	}
}

func TestCargoSegregation_CannotShareCabin(t *testing.T) {
	if err := CargoEnergyStorage.CanShareCabinWith(CargoPowerBattery); err == nil {
		t.Fatal("expected segregation error between energy storage and power battery")
	}
	if err := CargoEnergyStorage.CanShareCabinWith(CargoEnergyStorage); err != nil {
		t.Fatalf("same-type sharing should be allowed: %v", err)
	}
}
