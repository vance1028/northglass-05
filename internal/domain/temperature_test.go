package domain

import (
	"testing"
	"time"
)

func TestRecordSample_NoDeviation_NoAlert(t *testing.T) {
	m := NewTemperatureMonitor()
	m.SetTemperature("s1", -20.0)
	base := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	alert, backfill := m.RecordSample(TemperatureSample{
		SlotID: "s1", Timestamp: base, TempC: -19.5, SetTempC: -20.0, Source: SourcePrimary,
	})
	if alert != nil {
		t.Fatal("expected no alert for in-range reading")
	}
	if len(backfill) != 0 {
		t.Fatal("expected no backfill for in-range reading")
	}
}

func TestRecordSample_SustainedDeviation_TriggersAlert(t *testing.T) {
	m := NewTemperatureMonitor()
	m.SetTemperature("s1", -20.0)
	base := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	// Three readings 15 minutes apart, all deviating >=2°C, spanning 30 minutes.
	for _, offset := range []time.Duration{0, 15 * time.Minute, 30 * time.Minute} {
		_, _ = m.RecordSample(TemperatureSample{
			SlotID: "s1", Timestamp: base.Add(offset), TempC: -16.0, SetTempC: -20.0, Source: SourcePrimary,
		})
	}
	alert := m.ActiveAlert("s1")
	if alert == nil {
		t.Fatal("expected active alert after sustained deviation")
	}
	if !alert.BackupEngaged {
		t.Fatal("expected backup to be engaged")
	}
	if !alert.NotifiedCaptain || !alert.NotifiedOwner {
		t.Fatal("expected bidirectional notification flags")
	}
}

func TestRecordSample_InterruptedDeviation_NoAlert(t *testing.T) {
	m := NewTemperatureMonitor()
	m.SetTemperature("s1", -20.0)
	base := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	// deviate, recover, deviate -> continuity broken, span too short.
	_, _ = m.RecordSample(TemperatureSample{SlotID: "s1", Timestamp: base, TempC: -16.0, SetTempC: -20.0})
	_, _ = m.RecordSample(TemperatureSample{SlotID: "s1", Timestamp: base.Add(15 * time.Minute), TempC: -19.5, SetTempC: -20.0})
	_, _ = m.RecordSample(TemperatureSample{SlotID: "s1", Timestamp: base.Add(30 * time.Minute), TempC: -16.0, SetTempC: -20.0})
	if m.ActiveAlert("s1") != nil {
		t.Fatal("did not expect alert with interrupted deviation")
	}
}

func TestRecordSample_Recovers_ResolvesAlert(t *testing.T) {
	m := NewTemperatureMonitor()
	m.SetTemperature("s1", -20.0)
	base := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	for _, offset := range []time.Duration{0, 15 * time.Minute, 30 * time.Minute} {
		_, _ = m.RecordSample(TemperatureSample{SlotID: "s1", Timestamp: base.Add(offset), TempC: -16.0, SetTempC: -20.0})
	}
	if m.ActiveAlert("s1") == nil {
		t.Fatal("expected alert before recovery")
	}
	_, _ = m.RecordSample(TemperatureSample{SlotID: "s1", Timestamp: base.Add(45 * time.Minute), TempC: -20.0, SetTempC: -20.0})
	if m.ActiveAlert("s1") != nil {
		t.Fatal("expected alert resolved after recovery")
	}
}

func TestEngageBackup_BackfillsRecords(t *testing.T) {
	m := NewTemperatureMonitor()
	m.SetTemperature("s1", -20.0)
	base := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	var backfill []TemperatureSample
	for _, offset := range []time.Duration{0, 15 * time.Minute, 30 * time.Minute} {
		_, bf := m.RecordSample(TemperatureSample{SlotID: "s1", Timestamp: base.Add(offset), TempC: -16.0, SetTempC: -20.0})
		backfill = append(backfill, bf...)
	}
	if len(backfill) == 0 {
		t.Fatal("expected backfilled records when backup engages")
	}
	for _, bs := range backfill {
		if bs.Source != SourceBackup {
			t.Fatalf("backfill source = %s, want backup", bs.Source)
		}
		if bs.TempC != -20.0 {
			t.Fatalf("backfill temp = %v, want -20.0 (set point)", bs.TempC)
		}
	}
	// The backfilled records should now appear in the slot's sample history.
	samples := m.Samples("s1")
	sawBackup := false
	for _, s := range samples {
		if s.Source == SourceBackup {
			sawBackup = true
			break
		}
	}
	if !sawBackup {
		t.Fatal("backup samples not present in slot history")
	}
}
