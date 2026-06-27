package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSendPhotoToTargetsChatID(t *testing.T) {
	var gotChatID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseMultipartForm(1 << 20)
		gotChatID = r.FormValue("chat_id")
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	tg := NewTelegram("T", "555", "")
	tg.base = srv.URL
	tg.httpc = srv.Client()
	if err := tg.SendPhotoTo("9001", []byte("PNG"), "hi"); err != nil {
		t.Fatalf("SendPhotoTo: %v", err)
	}
	if gotChatID != "9001" {
		t.Fatalf("chat_id = %q, want 9001 (the explicit recipient, not the group)", gotChatID)
	}
}

func TestAwaitReplyFromAcceptsFallbackChat(t *testing.T) {
	// The seed getUpdates (no offset) returns empty so offset stays 0; the next
	// call (offset=0) returns the messages — mirrors the solver_test.go pattern.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			w.Write([]byte(`{"ok":true,"result":{"id":42}}`))
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			if r.URL.Query().Get("offset") == "" {
				w.Write([]byte(`{"result":[]}`))
				return
			}
			// The group message (555) is the NEWEST update, so the newest-first
			// scan hits it first and must REJECT it (not in the allowed set)
			// before reaching the fallback DM reply (9001) — exercising the
			// rejection path, not just the accept path.
			w.Write([]byte(`{"result":[
				{"update_id":5,"message":{"chat":{"id":9001},"text":"HUM9"}},
				{"update_id":6,"message":{"chat":{"id":555},"text":"WRONG"}}
			]}`))
		default:
			w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()
	tg := NewTelegram("T", "555", "")
	tg.base = srv.URL
	tg.httpc = srv.Client()
	code, err := tg.AwaitReplyFrom(context.Background(), 5*time.Second, []string{"9001", "9002"})
	if err != nil {
		t.Fatalf("AwaitReplyFrom: %v", err)
	}
	if code != "HUM9" {
		t.Fatalf("code = %q, want HUM9 (reply from allowed fallback chat 9001)", code)
	}
}
