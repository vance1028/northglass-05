package scheduler

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/arcticexpress/coldchain/internal/app"
	"github.com/arcticexpress/coldchain/internal/domain"
	"github.com/arcticexpress/coldchain/internal/store"
)

func TestScheduler_RunOnce_ReleasesOverdue(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	current := now
	clock := func() time.Time { return current }
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	svc := app.New(st, app.WithClock(clock))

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

	// Advance past the deposit window, then run one scheduler pass.
	current = now.Add(25 * time.Hour)
	sched := New(svc, time.Hour)
	sched.RunOnce()

	b1, _ := svc.GetBooking("b1")
	if b1.Status != domain.BookingReleased {
		t.Fatalf("status = %s, want released", b1.Status)
	}
}

func TestScheduler_StartStop(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	svc := app.New(st)
	sched := New(svc, 5*time.Millisecond)
	sched.Start()
	// Allow a couple of ticks to fire.
	time.Sleep(20 * time.Millisecond)
	// Stop must return promptly without hanging.
	done := make(chan struct{})
	go func() {
		sched.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("scheduler did not stop within 1s")
	}
	// Repeated shutdown requests must be safe for graceful-shutdown callers.
	sched.Stop()
}
