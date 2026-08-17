package app

import (
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/arcticexpress/coldchain/internal/domain"
	"github.com/arcticexpress/coldchain/internal/store"
)

// manualClock is a controllable clock for deterministic time-based tests.
type manualClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *manualClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *manualClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func newTestService(t *testing.T, clock func() time.Time) (*Service, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	return New(st, WithClock(clock)), st
}

func setupVoyage(t *testing.T, svc *Service, voyageID string, dep time.Time) {
	t.Helper()
	if err := svc.CreateVoyage(voyageID, domain.RouteArctic, dep, dep.Add(30*24*time.Hour)); err != nil {
		t.Fatalf("create voyage: %v", err)
	}
	if err := svc.AddCabin(voyageID, "c-es", domain.CargoEnergyStorage); err != nil {
		t.Fatalf("add es cabin: %v", err)
	}
	if err := svc.AddCabin(voyageID, "c-pb", domain.CargoPowerBattery); err != nil {
		t.Fatalf("add pb cabin: %v", err)
	}
	if err := svc.AddSlot(voyageID, "s1", "c-es"); err != nil {
		t.Fatalf("add slot s1: %v", err)
	}
	if err := svc.AddSlot(voyageID, "s2", "c-pb"); err != nil {
		t.Fatalf("add slot s2: %v", err)
	}
}

func TestLockSlot_DGSegregation(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	svc, _ := newTestService(t, func() time.Time { return now })
	dep := now.Add(10 * 24 * time.Hour)
	setupVoyage(t, svc, "v1", dep)

	if err := svc.LockSlot("b-es", "v1", "owner1", domain.CargoEnergyStorage); err != nil {
		t.Fatalf("lock es: %v", err)
	}
	if err := svc.LockSlot("b-pb", "v1", "owner2", domain.CargoPowerBattery); err != nil {
		t.Fatalf("lock pb: %v", err)
	}
	bes, _ := svc.GetBooking("b-es")
	bpb, _ := svc.GetBooking("b-pb")
	if bes.CabinID == bpb.CabinID {
		t.Fatalf("energy storage and power battery share cabin %s", bes.CabinID)
	}
	if bes.CargoType != domain.CargoEnergyStorage || bpb.CargoType != domain.CargoPowerBattery {
		t.Fatal("cargo types not preserved on bookings")
	}
}

func TestLockSlot_ConcurrentNoDoubleBook(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	svc, _ := newTestService(t, func() time.Time { return now })
	dep := now.Add(10 * 24 * time.Hour)
	if err := svc.CreateVoyage("v1", domain.RouteArctic, dep, dep.Add(30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddCabin("v1", "c1", domain.CargoEnergyStorage); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddSlot("v1", "s1", "c1"); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	success, fail := 0, 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			err := svc.LockSlot("b"+strconv.Itoa(n), "v1", "owner", domain.CargoEnergyStorage)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				success++
			} else {
				fail++
			}
		}(i)
	}
	wg.Wait()
	if success != 1 {
		t.Fatalf("success = %d, want 1 (no double-booking)", success)
	}
	if fail != 9 {
		t.Fatalf("fail = %d, want 9", fail)
	}
}

func TestReleaseOverdue_AssignsWaitlistByDepositTime(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	clk := &manualClock{t: now}
	svc, _ := newTestService(t, clk.now)
	dep := now.Add(10 * 24 * time.Hour)
	if err := svc.CreateVoyage("v1", domain.RouteArctic, dep, dep.Add(30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddCabin("v1", "c1", domain.CargoEnergyStorage); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddSlot("v1", "s1", "c1"); err != nil {
		t.Fatal(err)
	}

	// owner1 locks the only slot but never pays the deposit.
	if err := svc.LockSlot("b1", "v1", "owner1", domain.CargoEnergyStorage); err != nil {
		t.Fatal(err)
	}

	// Two cargo owners join the waitlist at different times.
	clk.set(now.Add(1 * time.Hour))
	if err := svc.JoinWaitlist("w1", "v1", "owner3", domain.CargoEnergyStorage); err != nil {
		t.Fatal(err)
	}
	clk.set(now.Add(2 * time.Hour))
	if err := svc.JoinWaitlist("w2", "v1", "owner4", domain.CargoEnergyStorage); err != nil {
		t.Fatal(err)
	}

	// Advance past the deposit window: b1 is overdue and released.
	clk.set(now.Add(25 * time.Hour))
	released, err := svc.ReleaseOverdueBookings()
	if err != nil {
		t.Fatalf("release: %v", err)
	}
	if released != 1 {
		t.Fatalf("released = %d, want 1", released)
	}

	// The earliest deposit (owner3) should have captured the released slot.
	b3, err := svc.GetBooking("wl-w1")
	if err != nil {
		t.Fatalf("earliest waitlist entry not fulfilled: %v", err)
	}
	if b3.CargoOwnerID != "owner3" {
		t.Fatalf("expected owner3 (earliest deposit), got %s", b3.CargoOwnerID)
	}
	if b3.Status != domain.BookingConfirmed {
		t.Fatalf("waitlist booking status = %s, want confirmed", b3.Status)
	}
	// owner4 should still be waiting.
	if _, err := svc.GetBooking("wl-w2"); err == nil {
		t.Fatal("owner4 should not have been fulfilled (no slot left)")
	}
}

func TestReassignDelayedBookings(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	clk := &manualClock{t: now}
	notifier := NewLogNotifier()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	svc := New(st, WithClock(clk.now), WithNotifier(notifier))

	// v1 (arctic) departs in 48h; v2 (arctic) departs later; suez as fallback.
	dep1 := now.Add(48 * time.Hour)
	if err := svc.CreateVoyage("v1", domain.RouteArctic, dep1, dep1.Add(20*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddCabin("v1", "c1", domain.CargoEnergyStorage); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddSlot("v1", "s1", "c1"); err != nil {
		t.Fatal(err)
	}
	dep2 := now.Add(10 * 24 * time.Hour)
	if err := svc.CreateVoyage("v2", domain.RouteArctic, dep2, dep2.Add(25*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddCabin("v2", "c2", domain.CargoEnergyStorage); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddSlot("v2", "s2", "c2"); err != nil {
		t.Fatal(err)
	}

	if err := svc.LockSlot("b1", "v1", "owner1", domain.CargoEnergyStorage); err != nil {
		t.Fatal(err)
	}
	if err := svc.PayDeposit("b1"); err != nil {
		t.Fatal(err)
	}

	// Report a delay; v1 is within the 72h reassignment window (48h < 72h).
	if err := svc.ReportDelay("v1", "arctic ice buildup"); err != nil {
		t.Fatal(err)
	}
	n, err := svc.ReassignDelayedBookings()
	if err != nil {
		t.Fatalf("reassign: %v", err)
	}
	if n != 1 {
		t.Fatalf("reassigned = %d, want 1", n)
	}

	b1, _ := svc.GetBooking("b1")
	if b1.Status != domain.BookingReassigned {
		t.Fatalf("status = %s, want reassigned", b1.Status)
	}
	if b1.ReassignedToVoyage != "v2" {
		t.Fatalf("reassigned to %s, want v2", b1.ReassignedToVoyage)
	}
	if b1.VoyageID != "v2" || b1.SlotID != "s2" {
		t.Fatalf("booking not moved to v2/s2: voyage=%s slot=%s", b1.VoyageID, b1.SlotID)
	}

	// The destination-port agent must have received the revised ETA.
	if len(notifier.Agents) == 0 {
		t.Fatal("expected destination-agent ETA notification")
	}
	notif := notifier.Agents[0]
	if notif.VoyageID != "v2" {
		t.Fatalf("agent notif voyage = %s, want v2", notif.VoyageID)
	}
	// Customs deadline must be within 24h after the revised ETA.
	if notif.CustomsDeadline.Sub(notif.RevisedETA) > domain.CustomsWindow {
		t.Fatalf("customs deadline exceeds 24h after arrival")
	}
}

func TestRecordTemperatureSample_BidirectionalAlert(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	notifier := NewLogNotifier()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	svc := New(st, WithClock(func() time.Time { return now }), WithNotifier(notifier))

	dep := now.Add(10 * 24 * time.Hour)
	if err := svc.CreateVoyage("v1", domain.RouteArctic, dep, dep.Add(30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddCabin("v1", "c1", domain.CargoEnergyStorage); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddSlot("v1", "s1", "c1"); err != nil {
		t.Fatal(err)
	}
	if err := svc.LockSlot("b1", "v1", "owner1", domain.CargoEnergyStorage); err != nil {
		t.Fatal(err)
	}
	if err := svc.PayDeposit("b1"); err != nil {
		t.Fatal(err)
	}

	base := time.Date(2026, 8, 5, 10, 0, 0, 0, time.UTC)
	for _, off := range []time.Duration{0, 15 * time.Minute, 30 * time.Minute} {
		_, err := svc.RecordTemperatureSample(domain.TemperatureSample{
			SlotID: "s1", Timestamp: base.Add(off), TempC: -16.0, SetTempC: -20.0,
		})
		if err != nil {
			t.Fatalf("record sample: %v", err)
		}
	}

	if len(notifier.Captain) == 0 {
		t.Fatal("expected captain notification")
	}
	if len(notifier.Owners) == 0 {
		t.Fatal("expected cargo-owner notification")
	}
	alerts := svc.GetAlerts("s1")
	if len(alerts) == 0 || !alerts[0].BackupEngaged {
		t.Fatal("expected persisted alert with backup engaged")
	}
}
