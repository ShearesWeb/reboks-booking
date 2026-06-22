// Package model holds the REBOKS booking domain types. Enum string values
// mirror the intranet enum.* Postgres types exactly so pgx scan/cast works.
package model

// FacilityType mirrors enum.facility_type.
type FacilityType string

const (
	FacilitySheares  FacilityType = "sheares"
	FacilityReboks   FacilityType = "reboks"
	FacilityNUS      FacilityType = "nus"
	FacilityExternal FacilityType = "external"
)

// BookingStatus mirrors enum.booking_status.
type BookingStatus string

const (
	StatusAvailable  BookingStatus = "available"
	StatusPending    BookingStatus = "pending"
	StatusConflicted BookingStatus = "conflicted"
	StatusConfirmed  BookingStatus = "confirmed"
)
