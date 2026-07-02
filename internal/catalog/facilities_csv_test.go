package catalog

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestWriteFacilitiesCSV(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "reboks.csv")
	facs := []model.Facility{
		{Venue: "B Venue", SubVenue: "Z"},
		{Venue: "A Venue", SubVenue: "Y"},
		{Venue: "A Venue", SubVenue: "X"},
	}
	if err := WriteFacilitiesCSV(p, facs); err != nil {
		t.Fatalf("WriteFacilitiesCSV: %v", err)
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	want := "venue,sub_venue\nA Venue,X\nA Venue,Y\nB Venue,Z\n"
	if string(got) != want {
		t.Fatalf("csv =\n%q\nwant\n%q", got, want)
	}
}
