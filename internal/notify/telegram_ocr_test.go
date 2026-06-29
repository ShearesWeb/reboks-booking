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

func TestAwaitReplyChannelOrAcceptsChannelAndExtra(t *testing.T) {
	// AwaitReplyChannelOr accepts the channel (555) AND extra fallback DMs (9001),
	// and rejects an unrelated chat (999). The unrelated message is the NEWEST so
	// the newest-first scan must reject it before reaching the accepted reply.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			w.Write([]byte(`{"ok":true,"result":{"id":42}}`))
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			if r.URL.Query().Get("offset") == "" {
				w.Write([]byte(`{"result":[]}`))
				return
			}
			w.Write([]byte(`{"result":[
				{"update_id":5,"message":{"chat":{"id":555},"text":"FROMCHANNEL"}},
				{"update_id":6,"message":{"chat":{"id":999},"text":"UNRELATED"}}
			]}`))
		default:
			w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()
	tg := NewTelegram("T", "555", "")
	tg.base = srv.URL
	tg.httpc = srv.Client()
	code, err := tg.AwaitReplyChannelOr(context.Background(), 5*time.Second, []string{"9001", "9002"})
	if err != nil {
		t.Fatalf("AwaitReplyChannelOr: %v", err)
	}
	if code != "FROMCHANNEL" {
		t.Fatalf("code = %q, want FROMCHANNEL (channel reply accepted, unrelated 999 rejected)", code)
	}
}

func TestAwaitReplyChannelOrAcceptsFallbackDM(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			w.Write([]byte(`{"ok":true,"result":{"id":42}}`))
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			if r.URL.Query().Get("offset") == "" {
				w.Write([]byte(`{"result":[]}`))
				return
			}
			w.Write([]byte(`{"result":[{"update_id":7,"message":{"chat":{"id":9001},"text":"FROMDM"}}]}`))
		default:
			w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()
	tg := NewTelegram("T", "555", "")
	tg.base = srv.URL
	tg.httpc = srv.Client()
	code, err := tg.AwaitReplyChannelOr(context.Background(), 5*time.Second, []string{"9001"})
	if err != nil || code != "FROMDM" {
		t.Fatalf("got %q err=%v, want FROMDM (fallback DM reply accepted)", code, err)
	}
}
