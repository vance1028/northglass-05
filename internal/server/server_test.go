package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/arcticexpress/coldchain/internal/app"
	"github.com/arcticexpress/coldchain/internal/domain"
	"github.com/arcticexpress/coldchain/internal/store"
)

func newTestServer(t *testing.T) (*Server, *app.Service) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	svc := app.New(st, app.WithClock(func() time.Time { return now }))
	return New(svc), svc
}

func doRequest(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == nil {
		r = httptest.NewRequest(method, path, nil)
	} else {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		r = httptest.NewRequest(method, path, bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestHTTP_CreateVoyageAndLockSlot(t *testing.T) {
	srv, svc := newTestServer(t)
	dep := time.Date(2026, 8, 10, 10, 0, 0, 0, time.UTC)

	w := doRequest(t, srv.Handler(), "POST", "/voyages", map[string]string{
		"id": "v1", "route": "arctic",
		"departure_at": dep.Format(time.RFC3339),
		"eta":          dep.Add(30 * 24 * time.Hour).Format(time.RFC3339),
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create voyage: %d %s", w.Code, w.Body.String())
	}

	if err := svc.AddCabin("v1", "c1", domain.CargoEnergyStorage); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddSlot("v1", "s1", "c1"); err != nil {
		t.Fatal(err)
	}

	w = doRequest(t, srv.Handler(), "POST", "/bookings", map[string]string{
		"id": "b1", "voyage_id": "v1", "cargo_owner_id": "owner1", "cargo_type": "energy_storage",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create booking: %d %s", w.Code, w.Body.String())
	}

	w = doRequest(t, srv.Handler(), "GET", "/bookings/b1", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get booking: %d", w.Code)
	}
	var b domain.Booking
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if b.Status != domain.BookingLocked {
		t.Fatalf("status = %s, want locked", b.Status)
	}
}

func TestHTTP_DepositIdempotent(t *testing.T) {
	srv, svc := newTestServer(t)
	dep := time.Date(2026, 8, 10, 10, 0, 0, 0, time.UTC)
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

	for i := 0; i < 2; i++ {
		w := doRequest(t, srv.Handler(), "POST", "/bookings/b1/deposit", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("deposit %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	b, _ := svc.GetBooking("b1")
	if b.Status != domain.BookingConfirmed {
		t.Fatalf("status = %s, want confirmed", b.Status)
	}
}

func TestHTTP_TemperatureAlert(t *testing.T) {
	srv, svc := newTestServer(t)
	dep := time.Date(2026, 8, 10, 10, 0, 0, 0, time.UTC)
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
		w := doRequest(t, srv.Handler(), "POST", "/temperature/samples", map[string]any{
			"slot_id": "s1", "timestamp": base.Add(off).Format(time.RFC3339),
			"temp_c": -16.0, "set_temp_c": -20.0,
		})
		if w.Code != http.StatusOK {
			t.Fatalf("sample: %d %s", w.Code, w.Body.String())
		}
	}

	w := doRequest(t, srv.Handler(), "GET", "/temperature/s1/alerts", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("alerts: %d", w.Code)
	}
	var alerts []domain.TempAlert
	if err := json.Unmarshal(w.Body.Bytes(), &alerts); err != nil {
		t.Fatalf("unmarshal alerts: %v", err)
	}
	if len(alerts) == 0 {
		t.Fatal("expected at least one alert")
	}
	if !alerts[0].BackupEngaged {
		t.Fatal("expected backup engaged on alert")
	}
}

func TestHTTP_Health(t *testing.T) {
	srv, _ := newTestServer(t)
	w := doRequest(t, srv.Handler(), "GET", "/health", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("health: %d", w.Code)
	}
}

func TestHTTP_BadVoyageReturnsError(t *testing.T) {
	srv, _ := newTestServer(t)
	w := doRequest(t, srv.Handler(), "POST", "/voyages", map[string]string{
		"id": "v1", "route": "bogus",
		"departure_at": "2026-08-10T10:00:00Z",
		"eta":          "2026-09-10T10:00:00Z",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid route, got %d", w.Code)
	}
}
