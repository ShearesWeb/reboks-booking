package reboks

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSelectGroupGetThenPost(t *testing.T) {
	var methods []string
	var postForm string
	mux := http.NewServeMux()
	mux.HandleFunc("/profile/supplementary", func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		if r.Method == "GET" {
			w.Write([]byte(`<input name="csrf_test_name" value="grpTok">`))
			return
		}
		r.ParseForm()
		postForm = r.PostForm.Encode()
		w.Write([]byte(`<div>ok</div>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv)
	if err := c.SelectGroup("5456-104358"); err != nil {
		t.Fatal(err)
	}
	if len(methods) != 2 || methods[0] != "GET" || methods[1] != "POST" {
		t.Fatalf("methods = %v, want [GET POST]", methods)
	}
	for _, want := range []string{"csrf_test_name=grpTok", "sid=5456-104358"} {
		if !containsSub(postForm, want) {
			t.Errorf("post form %q missing %q", postForm, want)
		}
	}
}

func TestInitExclusiveSession(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Write([]byte("<html>exclusive</html>"))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	if err := c.InitExclusiveSession(); err != nil {
		t.Fatal(err)
	}
	want := "/facilities/group_exclusive_booking"
	if path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
}

func containsSub(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
