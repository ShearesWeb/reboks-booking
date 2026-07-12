package notify

import "testing"

// extractReplyText mirrors AwaitReply's accept-map construction (channel +
// linked chat) so the table below can drive extractReplyFrom directly.
func extractReplyText(raw []byte, channelID, linkedChatID string, botID int64) string {
	accept := map[string]bool{channelID: true}
	if linkedChatID != "" {
		accept[linkedChatID] = true
	}
	return extractReplyFrom(raw, accept, channelID, botID)
}

func TestEscapeHTML(t *testing.T) {
	if got := escapeHTML(`a & b < c > d`); got != "a &amp; b &lt; c &gt; d" {
		t.Fatalf("escapeHTML = %q", got)
	}
}

func TestExtractReplyText(t *testing.T) {
	cases := []struct {
		name         string
		raw          string
		channelID    string
		linkedChatID string
		botID        int64
		want         string
	}{
		{
			name:      "latest from configured chat",
			raw:       `{"result":[{"update_id":1,"message":{"chat":{"id":555},"text":"ABCD"}},{"update_id":2,"message":{"chat":{"id":555},"text":"WXYZ"}}]}`,
			channelID: "555", want: "WXYZ",
		},
		{
			name:      "ignores other chats",
			raw:       `{"result":[{"update_id":1,"message":{"chat":{"id":999},"text":"nope"}}]}`,
			channelID: "555", want: "",
		},
		{
			name:      "no updates",
			raw:       `{"result":[]}`,
			channelID: "555", want: "",
		},
		{
			name:      "trims whitespace",
			raw:       `{"result":[{"update_id":1,"message":{"chat":{"id":555},"text":"  AB12  "}}]}`,
			channelID: "555", want: "AB12",
		},
		{
			name:      "edited_message",
			raw:       `{"result":[{"update_id":1,"edited_message":{"chat":{"id":555},"text":"ED99"}}]}`,
			channelID: "555", want: "ED99",
		},
		{
			name:      "anon comment in linked group",
			raw:       `{"result":[{"update_id":199,"message":{"message_id":218,"from":{"id":777000},"sender_chat":{"id":-1002437243104,"type":"channel"},"chat":{"id":-1003810419798},"is_automatic_forward":true,"text":"forward"}},{"update_id":200,"message":{"from":{"id":1087968824,"is_bot":true},"sender_chat":{"id":-1003810419798},"chat":{"id":-1003810419798},"text":"ai2wL"}}]}`,
			channelID: "-1002437243104", linkedChatID: "-1003810419798", want: "ai2wL",
		},
		{
			name:      "auto-forward ignored",
			raw:       `{"result":[{"update_id":199,"message":{"from":{"id":777000},"sender_chat":{"id":-1002437243104},"chat":{"id":-1003810419798},"is_automatic_forward":true,"text":"forward"}}]}`,
			channelID: "-1002437243104", linkedChatID: "-1003810419798", want: "",
		},
		{
			name:      "service 777000 ignored",
			raw:       `{"result":[{"update_id":5,"message":{"chat":{"id":-1003810419798},"from":{"id":777000},"text":"service"}}]}`,
			channelID: "-1002437243104", linkedChatID: "-1003810419798", want: "",
		},
		{
			name:      "channel echo ignored",
			raw:       `{"result":[{"update_id":6,"message":{"chat":{"id":-1003810419798},"sender_chat":{"id":-1002437243104},"text":"echo"}}]}`,
			channelID: "-1002437243104", linkedChatID: "-1003810419798", want: "",
		},
		{
			name:      "own bot ignored",
			raw:       `{"result":[{"update_id":7,"message":{"chat":{"id":-1003810419798},"from":{"id":42},"text":"mine"}}]}`,
			channelID: "-1002437243104", linkedChatID: "-1003810419798", botID: 42, want: "",
		},
		{
			name:      "no linkedChatId does not read group (original bug)",
			raw:       `{"result":[{"update_id":200,"message":{"from":{"id":1087968824,"is_bot":true},"sender_chat":{"id":-1003810419798},"chat":{"id":-1003810419798},"text":"ai2wL"}}]}`,
			channelID: "-1002437243104", want: "",
		},
		{
			name:      "channel_post route",
			raw:       `{"result":[{"update_id":9,"channel_post":{"chat":{"id":-1002437243104,"type":"channel"},"text":"Zx9Qa"}}]}`,
			channelID: "-1002437243104", want: "Zx9Qa",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := extractReplyText([]byte(c.raw), c.channelID, c.linkedChatID, c.botID)
			if got != c.want {
				t.Fatalf("extractReplyText = %q, want %q", got, c.want)
			}
		})
	}
}
