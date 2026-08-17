package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/arcticexpress/coldchain/internal/app"
	"github.com/arcticexpress/coldchain/internal/domain"
)

// Server exposes the cold-chain workflow over HTTP using the standard mux.
type Server struct {
	service *app.Service
	mux     *http.ServeMux
}

// New creates a server wired to the given service.
func New(svc *app.Service) *Server {
	s := &Server{service: svc, mux: http.NewServeMux()}
	s.routes()
	return s
}

// Handler returns the configured HTTP handler.
func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) routes() {
	s.mux.HandleFunc("GET /health", s.health)

	s.mux.HandleFunc("POST /voyages", s.createVoyage)
	s.mux.HandleFunc("GET /voyages", s.listVoyages)
	s.mux.HandleFunc("GET /voyages/{id}", s.getVoyage)
	s.mux.HandleFunc("POST /voyages/{id}/cabins", s.addCabin)
	s.mux.HandleFunc("POST /voyages/{id}/slots", s.addSlot)
	s.mux.HandleFunc("POST /voyages/{id}/delay", s.reportDelay)
	s.mux.HandleFunc("GET /voyages/{id}/eta", s.getETA)

	s.mux.HandleFunc("POST /bookings", s.createBooking)
	s.mux.HandleFunc("GET /bookings/{id}", s.getBooking)
	s.mux.HandleFunc("POST /bookings/{id}/deposit", s.payDeposit)
	s.mux.HandleFunc("POST /bookings/{id}/precool", s.completePreCooling)
	s.mux.HandleFunc("POST /bookings/{id}/tempcurve", s.uploadTempCurve)

	s.mux.HandleFunc("POST /waitlist", s.joinWaitlist)

	s.mux.HandleFunc("POST /temperature/samples", s.recordSample)
	s.mux.HandleFunc("GET /temperature/{slotId}/alerts", s.getAlerts)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) createVoyage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID          string `json:"id"`
		Route       string `json:"route"`
		DepartureAt string `json:"departure_at"`
		ETA         string `json:"eta"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	dep, err := time.Parse(time.RFC3339, req.DepartureAt)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid departure_at (use RFC3339)")
		return
	}
	eta, err := time.Parse(time.RFC3339, req.ETA)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid eta (use RFC3339)")
		return
	}
	if err := s.service.CreateVoyage(req.ID, domain.Route(req.Route), dep, eta); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": req.ID})
}

func (s *Server) listVoyages(w http.ResponseWriter, _ *http.Request) {
	voyages, err := s.service.ListVoyages()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, voyages)
}

func (s *Server) getVoyage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	v, err := s.service.GetVoyage(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) addCabin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		CabinID   string `json:"cabin_id"`
		CargoType string `json:"cargo_type"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.service.AddCabin(id, req.CabinID, domain.CargoType(req.CargoType)); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"cabin_id": req.CabinID})
}

func (s *Server) addSlot(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		SlotID  string `json:"slot_id"`
		CabinID string `json:"cabin_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.service.AddSlot(id, req.SlotID, req.CabinID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"slot_id": req.SlotID})
}

func (s *Server) reportDelay(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Reason string `json:"reason"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.service.ReportDelay(id, req.Reason); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"voyage_id": id, "status": "delayed"})
}

func (s *Server) getETA(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	eta, deadline, err := s.service.GetVoyageETA(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"voyage_id":        id,
		"eta":              eta.Format(time.RFC3339),
		"customs_deadline": deadline.Format(time.RFC3339),
	})
}

func (s *Server) createBooking(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID           string `json:"id"`
		VoyageID     string `json:"voyage_id"`
		CargoOwnerID string `json:"cargo_owner_id"`
		CargoType    string `json:"cargo_type"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.service.LockSlot(req.ID, req.VoyageID, req.CargoOwnerID, domain.CargoType(req.CargoType)); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	b, _ := s.service.GetBooking(req.ID)
	writeJSON(w, http.StatusCreated, b)
}

func (s *Server) getBooking(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	b, err := s.service.GetBooking(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) payDeposit(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.service.PayDeposit(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	b, _ := s.service.GetBooking(id)
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) completePreCooling(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.service.CompletePreCooling(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	b, _ := s.service.GetBooking(id)
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) uploadTempCurve(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.service.UploadTempCurve(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	b, _ := s.service.GetBooking(id)
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) joinWaitlist(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID           string `json:"id"`
		VoyageID     string `json:"voyage_id"`
		CargoOwnerID string `json:"cargo_owner_id"`
		CargoType    string `json:"cargo_type"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.service.JoinWaitlist(req.ID, req.VoyageID, req.CargoOwnerID, domain.CargoType(req.CargoType)); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": req.ID, "status": "waitlisted"})
}

func (s *Server) recordSample(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SlotID    string  `json:"slot_id"`
		Timestamp string  `json:"timestamp"`
		TempC     float64 `json:"temp_c"`
		SetTempC  float64 `json:"set_temp_c"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ts, err := time.Parse(time.RFC3339, req.Timestamp)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid timestamp (use RFC3339)")
		return
	}
	sample := domain.TemperatureSample{
		SlotID:    req.SlotID,
		Timestamp: ts,
		TempC:     req.TempC,
		SetTempC:  req.SetTempC,
		Source:    domain.SourcePrimary,
	}
	alert, err := s.service.RecordTemperatureSample(sample)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	resp := map[string]any{"slot_id": req.SlotID, "recorded": true}
	if alert != nil {
		resp["alert"] = alert
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) getAlerts(w http.ResponseWriter, r *http.Request) {
	slotID := r.PathValue("slotId")
	alerts := s.service.GetAlerts(slotID)
	if alerts == nil {
		alerts = []*domain.TempAlert{}
	}
	writeJSON(w, http.StatusOK, alerts)
}

// Server returns the listen address used by main. Kept here so the package has
// a stable default independent of configuration loading.
func DefaultListen() string { return ":49178" }

// String returns a human-readable identifier (useful for logs).
func (s *Server) String() string { return fmt.Sprintf("coldchain-server(%s)", DefaultListen()) }
