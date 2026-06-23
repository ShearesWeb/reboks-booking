// Package model holds the REBOKS booking domain types. Enum string values
// mirror the intranet enum.* Postgres types exactly so pgx scan/cast works.
package model

import "time"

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

// Facility is a catalog row in facilities. csv tags drive planear's
// field-level RecordUpdate.Changes (only tagged fields are diffed for updates).
type Facility struct {
	ID       int          `csv:"-"`
	Venue    string       `csv:"venue"`
	SubVenue string       `csv:"sub_venue"`
	Type     FacilityType `csv:"type"`
	Active   bool         `csv:"active"`
}

// BookingSchedule is the recurring recipe row the bot reads (booking_schedules).
// DayOfWeek: 0..6, 0 = Sunday (Go time.Weekday). Hour: 0..23 start hour.
// Priority: lower fires first. ReboksActivity: activity name for ID resolution.
type BookingSchedule struct {
	FacilityID     int
	DayOfWeek      int
	Hour           int
	Priority       int
	ReboksActivity string
}

// FacilityBooking is one secured hour (facility_bookings). Status is DB-default.
type FacilityBooking struct {
	FacilityID int
	BookedDate time.Time
	Hour       int
}

// Catalog is the scraped REBOKS hierarchy (config/reboks-catalog.json).
type Catalog struct {
	GeneratedAt  string         `json:"generatedAt"`
	GroupOneID   string         `json:"groupOneId"`
	GroupOneName string         `json:"groupOneName"`
	Venues       []CatalogVenue `json:"venues"`
}

type CatalogVenue struct {
	Venue     string            `json:"venue"`
	SubVenues []CatalogSubVenue `json:"subVenues"`
}

type CatalogSubVenue struct {
	SubVenue   string            `json:"subVenue"`
	Activities []CatalogActivity `json:"activities"`
}

type CatalogActivity struct {
	Activity   string `json:"activity"`
	ActivityID string `json:"activityId"`
	VenueID    string `json:"venueId"`
	SubVenueID string `json:"subVenueId"`
}

// ReboksIDs is the fire-time numeric triple for one activity.
type ReboksIDs struct {
	ActivityID string
	VenueID    string
	SubVenueID string
}

// Slot is one parsed live-search result row.
type Slot struct {
	RowNum   int
	Venue    string
	SubVenue string
	Date     string
	TimeFrom string
	TimeTo   string
}

// CartItem is one parsed cart line.
type CartItem struct {
	Activity string
	SubVenue string
	Date     string
	TimeFrom string
	TimeTo   string
}
