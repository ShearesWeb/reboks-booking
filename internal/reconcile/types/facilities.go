package types

// FacilityRecord is one facilities row in the CSV or database. Identity is
// (venue, sub_venue); type is always reboks and active is managed by apply
// (insert→true, delete→false), so neither is a CSV column.
type FacilityRecord struct {
	Venue    string `csv:"venue"`
	SubVenue string `csv:"sub_venue"`
}

// FacilityMap keys FacilityRecords by their extracted identity key.
type FacilityMap map[string]FacilityRecord
