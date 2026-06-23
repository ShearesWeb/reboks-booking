package config

import "testing"

func TestLoadCatalog(t *testing.T) {
	c, err := LoadCatalog("testdata/catalog.json")
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	if c.GroupOneID != "94" {
		t.Errorf("GroupOneID = %q, want 94", c.GroupOneID)
	}
	if len(c.Venues) != 1 || len(c.Venues[0].SubVenues) != 1 {
		t.Fatalf("unexpected venue shape: %+v", c.Venues)
	}
	if got := c.Venues[0].SubVenues[0].Activities[1].Activity; got != "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm" {
		t.Errorf("typo activity name not preserved: %q", got)
	}
}

func TestCatalogIndexLookup(t *testing.T) {
	c, err := LoadCatalog("testdata/catalog.json")
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	ix := NewCatalogIndex(c)

	ids, ok := ix.Lookup("Kent Ridge - Stadium", "Stadium Field 1", "Stadium Field No 1 (Halls/RCs)")
	if !ok {
		t.Fatal("daytime lookup miss")
	}
	if ids.ActivityID != "260" || ids.VenueID != "9" || ids.SubVenueID != "73" {
		t.Errorf("daytime ids = %+v", ids)
	}

	ids2, ok := ix.Lookup("Kent Ridge - Stadium", "Stadium Field 1", "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm")
	if !ok || ids2.ActivityID != "249" {
		t.Errorf("after-hours lookup = %+v ok=%v", ids2, ok)
	}

	if _, ok := ix.Lookup("Kent Ridge - Stadium", "Stadium Field 1", "Nope"); ok {
		t.Error("expected miss for unknown activity")
	}
	if _, ok := ix.Lookup("Nowhere", "Nope", "Nope"); ok {
		t.Error("expected miss for unknown venue")
	}
}
