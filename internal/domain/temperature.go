package domain

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// Temperature thresholds for cold-chain monitoring.
const (
	// TempDeviationThreshold is the allowed deviation from set point in °C.
	TempDeviationThreshold = 2.0
	// TempDeviationDuration is how long a deviation must persist to alert.
	TempDeviationDuration = 30 * time.Minute
	// BackupSampleInterval is the cadence used by the backup unit to backfill.
	BackupSampleInterval = 5 * time.Minute
)

// SampleSource identifies which unit produced a reading.
type SampleSource string

const (
	SourcePrimary SampleSource = "primary"
	SourceBackup  SampleSource = "backup"
)

// TemperatureSample is a single temperature reading from a slot.
type TemperatureSample struct {
	SlotID    string       `json:"slot_id"`
	Timestamp time.Time    `json:"timestamp"`
	TempC     float64      `json:"temp_c"`
	SetTempC  float64      `json:"set_temp_c"`
	Source    SampleSource `json:"source"`
}

// TempAlertStatus is the state of a temperature alert.
type TempAlertStatus string

const (
	TempAlertActive   TempAlertStatus = "active"
	TempAlertResolved TempAlertStatus = "resolved"
)

// TempAlert is raised when a slot sustains a temperature deviation.
type TempAlert struct {
	ID              string          `json:"id"`
	SlotID          string          `json:"slot_id"`
	BookingID       string          `json:"booking_id,omitempty"`
	StartedAt       time.Time       `json:"started_at"`
	ResolvedAt      *time.Time      `json:"resolved_at,omitempty"`
	MaxDeviation    float64         `json:"max_deviation"`
	Status          TempAlertStatus `json:"status"`
	NotifiedCaptain bool            `json:"notified_captain"`
	NotifiedOwner   bool            `json:"notified_owner"`
	BackupEngaged   bool            `json:"backup_engaged"`
}

// TemperatureMonitor evaluates temperature samples and raises alerts when a
// slot deviates from its set point for a sustained period. It also drives the
// backup unit that takes over and backfills missing temperature records.
type TemperatureMonitor struct {
	mu       sync.Mutex
	samples  map[string][]TemperatureSample
	alerts   map[string]*TempAlert
	setTemps map[string]float64
}

// NewTemperatureMonitor creates an empty monitor.
func NewTemperatureMonitor() *TemperatureMonitor {
	return &TemperatureMonitor{
		samples:  make(map[string][]TemperatureSample),
		alerts:   make(map[string]*TempAlert),
		setTemps: make(map[string]float64),
	}
}

// SetTemperature registers the target temperature for a slot.
func (m *TemperatureMonitor) SetTemperature(slotID string, setTemp float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setTemps[slotID] = setTemp
}

// RecordSample ingests a reading and returns a newly raised or updated alert
// together with any backfilled records produced by the backup unit.
func (m *TemperatureMonitor) RecordSample(sample TemperatureSample) (*TempAlert, []TemperatureSample) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.samples[sample.SlotID] = append(m.samples[sample.SlotID], sample)
	sort.Slice(m.samples[sample.SlotID], func(i, j int) bool {
		return m.samples[sample.SlotID][i].Timestamp.Before(m.samples[sample.SlotID][j].Timestamp)
	})

	return m.evaluateLocked(sample.SlotID, sample.Timestamp)
}

func (m *TemperatureMonitor) evaluateLocked(slotID string, now time.Time) (*TempAlert, []TemperatureSample) {
	setTemp := m.setTemps[slotID]
	samples := m.samples[slotID]
	if len(samples) == 0 {
		return nil, nil
	}
	last := samples[len(samples)-1]

	// Latest reading is back within range: resolve any active alert.
	if absFloat(last.TempC-setTemp) < TempDeviationThreshold {
		if alert, ok := m.alerts[slotID]; ok && alert.Status == TempAlertActive {
			alert.Status = TempAlertResolved
			resolved := now
			alert.ResolvedAt = &resolved
		}
		return nil, nil
	}

	// Walk backward over the contiguous deviating run ending at the last sample.
	runStart := len(samples) - 1
	for i := len(samples) - 2; i >= 0; i-- {
		if absFloat(samples[i].TempC-setTemp) < TempDeviationThreshold {
			break
		}
		runStart = i
	}
	span := samples[len(samples)-1].Timestamp.Sub(samples[runStart].Timestamp)
	if span < TempDeviationDuration {
		return nil, nil
	}

	// Sustained deviation: raise (or update) the alert and engage the backup.
	deviation := absFloat(last.TempC - setTemp)
	startTime := samples[runStart].Timestamp
	alert, exists := m.alerts[slotID]
	if !exists || alert.Status != TempAlertActive {
		alert = &TempAlert{
			ID:            fmt.Sprintf("alert-%s-%d", slotID, now.UnixNano()),
			SlotID:        slotID,
			StartedAt:     startTime,
			Status:        TempAlertActive,
			MaxDeviation:  deviation,
			BackupEngaged: true,
		}
		m.alerts[slotID] = alert
	} else if deviation > alert.MaxDeviation {
		alert.MaxDeviation = deviation
	}
	alert.NotifiedCaptain = true
	alert.NotifiedOwner = true

	backfill := m.backfillLocked(slotID, startTime, now, setTemp)
	return alert, backfill
}

// backfillLocked fills gaps in the deviation window with set-point records
// sourced from the backup unit, representing its takeover of temperature control.
func (m *TemperatureMonitor) backfillLocked(slotID string, from, to time.Time, setTemp float64) []TemperatureSample {
	existing := make(map[time.Time]bool)
	for _, s := range m.samples[slotID] {
		existing[s.Timestamp] = true
	}
	var backfill []TemperatureSample
	t := from.Add(BackupSampleInterval)
	for !t.After(to) {
		if !existing[t] {
			bs := TemperatureSample{
				SlotID:    slotID,
				Timestamp: t,
				TempC:     setTemp,
				SetTempC:  setTemp,
				Source:    SourceBackup,
			}
			m.samples[slotID] = append(m.samples[slotID], bs)
			backfill = append(backfill, bs)
		}
		t = t.Add(BackupSampleInterval)
	}
	sort.Slice(m.samples[slotID], func(i, j int) bool {
		return m.samples[slotID][i].Timestamp.Before(m.samples[slotID][j].Timestamp)
	})
	return backfill
}

// Samples returns a copy of the samples recorded for a slot.
func (m *TemperatureMonitor) Samples(slotID string) []TemperatureSample {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]TemperatureSample, len(m.samples[slotID]))
	copy(out, m.samples[slotID])
	return out
}

// ActiveAlert returns the active alert for a slot, if any.
func (m *TemperatureMonitor) ActiveAlert(slotID string) *TempAlert {
	m.mu.Lock()
	defer m.mu.Unlock()
	if alert, ok := m.alerts[slotID]; ok && alert.Status == TempAlertActive {
		cp := *alert
		return &cp
	}
	return nil
}

// AlertsForSlot returns copies of all alerts recorded for a slot.
func (m *TemperatureMonitor) AlertsForSlot(slotID string) []*TempAlert {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*TempAlert
	if alert, ok := m.alerts[slotID]; ok {
		cp := *alert
		out = append(out, &cp)
	}
	return out
}

// AllAlerts returns copies of all alerts.
func (m *TemperatureMonitor) AllAlerts() []*TempAlert {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*TempAlert, 0, len(m.alerts))
	for _, alert := range m.alerts {
		cp := *alert
		out = append(out, &cp)
	}
	return out
}

// Snapshot returns the persisted temperature state.
func (m *TemperatureMonitor) Snapshot() (map[string][]TemperatureSample, map[string]*TempAlert, map[string]float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	samples := make(map[string][]TemperatureSample, len(m.samples))
	for k, v := range m.samples {
		cp := make([]TemperatureSample, len(v))
		copy(cp, v)
		samples[k] = cp
	}
	alerts := make(map[string]*TempAlert, len(m.alerts))
	for k, v := range m.alerts {
		cp := *v
		alerts[k] = &cp
	}
	setTemps := make(map[string]float64, len(m.setTemps))
	for k, v := range m.setTemps {
		setTemps[k] = v
	}
	return samples, alerts, setTemps
}

// Rebuild restores monitor state from persisted data.
func (m *TemperatureMonitor) Rebuild(samples map[string][]TemperatureSample, alerts map[string]*TempAlert, setTemps map[string]float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.samples = make(map[string][]TemperatureSample)
	for k, v := range samples {
		m.samples[k] = append([]TemperatureSample(nil), v...)
	}
	m.alerts = make(map[string]*TempAlert)
	for k, v := range alerts {
		cp := *v
		m.alerts[k] = &cp
	}
	m.setTemps = make(map[string]float64)
	for k, v := range setTemps {
		m.setTemps[k] = v
	}
}

func absFloat(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
