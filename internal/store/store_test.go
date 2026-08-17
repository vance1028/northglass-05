package store

import (
	"errors"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/arcticexpress/coldchain/internal/domain"
)

func TestStore_PersistAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	dep := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	eta := dep.Add(30 * 24 * time.Hour)
	if err := st.Update(func(d *Data) error {
		v, _ := domain.NewVoyage("v1", domain.RouteArctic, dep, eta)
		if err := v.AddCabin("c1", domain.CargoEnergyStorage); err != nil {
			return err
		}
		if err := v.AddSlot("s1", "c1"); err != nil {
			return err
		}
		d.Voyages["v1"] = v
		b, _ := domain.NewBooking("b1", "v1", "s1", "c1", "owner1", domain.CargoEnergyStorage, dep)
		d.Bookings["b1"] = b
		return nil
	}); err != nil {
		t.Fatalf("update: %v", err)
	}

	st2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	var got *domain.Booking
	st2.View(func(d *Data) { got = d.Bookings["b1"] })
	if got == nil || got.ID != "b1" {
		t.Fatalf("booking not persisted: %+v", got)
	}
	var v *domain.Voyage
	st2.View(func(d *Data) { v = d.Voyages["v1"] })
	if v == nil || v.Slots["s1"] == nil || v.Cabins["c1"] == nil {
		t.Fatalf("voyage/slot/cabin not persisted: %+v", v)
	}
}

func TestStore_UpdateRollbackOnerror(t *testing.T) {
	st, _ := Open(filepath.Join(t.TempDir(), "state.json"))
	boom := errors.New("boom")
	err := st.Update(func(d *Data) error {
		d.Voyages["x"] = &domain.Voyage{ID: "x"}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	var count int
	st.View(func(d *Data) { count = len(d.Voyages) })
	if count != 0 {
		t.Fatalf("rollback failed: count = %d", count)
	}
}

func TestStore_ConcurrentAccess(t *testing.T) {
	st, _ := Open(filepath.Join(t.TempDir(), "state.json"))
	const n = 50
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := "v" + strconv.Itoa(idx)
			errs <- st.Update(func(d *Data) error {
				v, _ := domain.NewVoyage(id, domain.RouteArctic, time.Now(), time.Now().Add(24*time.Hour))
				d.Voyages[id] = v
				return nil
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent update: %v", err)
		}
	}
	var count int
	st.View(func(d *Data) { count = len(d.Voyages) })
	if count != n {
		t.Fatalf("count = %d, want %d", count, n)
	}
}
