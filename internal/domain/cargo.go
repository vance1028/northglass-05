package domain

import "fmt"

// CargoType identifies the kind of goods being shipped on the Arctic Express.
type CargoType string

const (
	// CargoEnergyStorage is a temperature-sensitive energy storage cabinet (储能柜).
	CargoEnergyStorage CargoType = "energy_storage"
	// CargoPowerBattery is a power battery pack (动力电池).
	CargoPowerBattery CargoType = "power_battery"
	// CargoGeneral is non-dangerous general cargo.
	CargoGeneral CargoType = "general"
)

// DGClass is the International Maritime Dangerous Goods (IMDG) class.
type DGClass string

const (
	// DGClassLithium corresponds to IMDG Class 9 lithium batteries.
	DGClassLithium DGClass = "9"
	// DGClassNone means the cargo is not regulated as dangerous goods.
	DGClassNone DGClass = "none"
)

// Valid reports whether the cargo type is recognized.
func (c CargoType) Valid() bool {
	switch c {
	case CargoEnergyStorage, CargoPowerBattery, CargoGeneral:
		return true
	default:
		return false
	}
}

// DGClass returns the dangerous-goods class for the cargo type.
func (c CargoType) DGClass() DGClass {
	switch c {
	case CargoEnergyStorage, CargoPowerBattery:
		return DGClassLithium
	default:
		return DGClassNone
	}
}

// RequiresTemperatureControl reports whether the cargo needs reefer control.
// Energy storage cabinets are temperature-sensitive and must be pre-cooled.
func (c CargoType) RequiresTemperatureControl() bool {
	return c == CargoEnergyStorage
}

// CanShareCabinWith returns an error when two cargo types violate segregation.
// Although both are IMDG Class 9, energy storage cabinets and power batteries
// must be stowed in separate cabins per the carrier's isolation rules.
func (c CargoType) CanShareCabinWith(other CargoType) error {
	if (c == CargoEnergyStorage && other == CargoPowerBattery) ||
		(c == CargoPowerBattery && other == CargoEnergyStorage) {
		return fmt.Errorf("energy storage and power battery must be segregated into different cabins")
	}
	return nil
}
