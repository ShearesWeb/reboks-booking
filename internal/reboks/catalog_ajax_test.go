package reboks

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCatalogAJAXGetters(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/facilities/ajax/getGroupFilterLevelTwoByFilterOne/94", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"categories":[{"category_id":"108","category_name":" Other Sports Activity "}]}`))
	})
	mux.HandleFunc("/facilities/ajax/getGroupActivityByFilterTwo/108", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"activities":[{"activity_id":"284","name":"Field No 1 (Halls/RCs) - After Hours (Start 9.30pm"}]}`))
	})
	mux.HandleFunc("/ajax/getVenues/284", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"venues":[{"venue_id":"9","name":"Kent Ridge - Stadium"}],"max_date":"2026-08-30"}`))
	})
	mux.HandleFunc("/facilities/ajax/getSubvenueVenue/9/284", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"venues":[{"venue_id":"73","name":"Stadium Field 1"}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv)

	cats, err := c.GetCategories("94")
	if err != nil || len(cats) != 1 || cats[0].ID != "108" || cats[0].Name != "Other Sports Activity" {
		t.Fatalf("cats = %+v err=%v", cats, err)
	}
	acts, err := c.GetActivities("108")
	if err != nil || len(acts) != 1 || acts[0].ID != "284" ||
		acts[0].Name != "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm" {
		t.Fatalf("acts = %+v err=%v", acts, err)
	}
	vens, err := c.GetVenues("284")
	if err != nil || len(vens) != 1 || vens[0].ID != "9" || vens[0].Name != "Kent Ridge - Stadium" {
		t.Fatalf("vens = %+v err=%v", vens, err)
	}
	subs, err := c.GetSubVenues("9", "284")
	if err != nil || len(subs) != 1 || subs[0].ID != "73" || subs[0].Name != "Stadium Field 1" {
		t.Fatalf("subs = %+v err=%v", subs, err)
	}
	_ = strings.TrimSpace // keep import if unused elsewhere
}
