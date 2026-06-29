package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const telegramServiceID int64 = 777000

func escapeHTML(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

type tgID int64

// UnmarshalJSON accepts a JSON number or numeric string id.
func (id *tgID) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*id = 0
		return nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return err
	}
	*id = tgID(n)
	return nil
}

type tgChat struct {
	ID tgID `json:"id"`
}
type tgFrom struct {
	ID tgID `json:"id"`
}
type tgMessage struct {
	Chat               tgChat  `json:"chat"`
	From               *tgFrom `json:"from"`
	SenderChat         *tgChat `json:"sender_chat"`
	IsAutomaticForward bool    `json:"is_automatic_forward"`
	Text               *string `json:"text"`
}
type tgUpdate struct {
	UpdateID          int64      `json:"update_id"`
	Message           *tgMessage `json:"message"`
	EditedMessage     *tgMessage `json:"edited_message"`
	ChannelPost       *tgMessage `json:"channel_post"`
	EditedChannelPost *tgMessage `json:"edited_channel_post"`
}
type tgUpdates struct {
	Result []tgUpdate `json:"result"`
}

// extractReplyText keeps the channel+linked-chat accept semantics for the
// Telegram-group solver; it delegates to extractReplyFrom.
func extractReplyText(raw []byte, channelID, linkedChatID string, botID int64) string {
	accept := map[string]bool{channelID: true}
	if linkedChatID != "" {
		accept[linkedChatID] = true
	}
	return extractReplyFrom(raw, accept, channelID, botID)
}

// extractReplyFrom scans 4 update kinds newest-first and returns the first
// trimmed text from a chat in accept, rejecting auto-forward / service 777000 /
// channel-echo (vs channelID) / own-bot. channelID is used only for the
// channel-echo reject and may be "".
func extractReplyFrom(raw []byte, accept map[string]bool, channelID string, botID int64) string {
	var u tgUpdates
	if err := json.Unmarshal(raw, &u); err != nil {
		return ""
	}
	for i := len(u.Result) - 1; i >= 0; i-- {
		up := u.Result[i]
		msg := up.Message
		if msg == nil {
			msg = up.EditedMessage
		}
		if msg == nil {
			msg = up.ChannelPost
		}
		if msg == nil {
			msg = up.EditedChannelPost
		}
		if msg == nil || msg.Text == nil {
			continue
		}
		if !accept[strconv.FormatInt(int64(msg.Chat.ID), 10)] {
			continue
		}
		if msg.IsAutomaticForward {
			continue
		}
		if msg.From != nil && int64(msg.From.ID) == telegramServiceID {
			continue
		}
		if channelID != "" && msg.SenderChat != nil && strconv.FormatInt(int64(msg.SenderChat.ID), 10) == channelID {
			continue
		}
		if botID != 0 && msg.From != nil && int64(msg.From.ID) == botID {
			continue
		}
		return strings.TrimSpace(*msg.Text)
	}
	return ""
}

// Telegram is the bot client + reply context. base/httpc are overridable for tests.
type Telegram struct {
	token        string
	chatID       string
	linkedChatID string
	botID        int64
	base         string
	httpc        *http.Client
	ctxResolved  bool
	mu           sync.Mutex
}

// NewTelegram builds a Telegram client. linkedChatID may be "" (resolved lazily).
func NewTelegram(token, chatID, linkedChatID string) *Telegram {
	return &Telegram{
		token:        token,
		chatID:       chatID,
		linkedChatID: linkedChatID,
		base:         "https://api.telegram.org",
		httpc:        &http.Client{},
	}
}

func (t *Telegram) api(method string) string {
	return t.base + "/bot" + t.token + "/" + method
}

// SendMessage ports send: HTML message with preview disabled.
func (t *Telegram) SendMessage(text string) error {
	payload, _ := json.Marshal(map[string]any{
		"chat_id":                  t.chatID,
		"text":                     text,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	})
	req, err := http.NewRequest(http.MethodPost, t.api("sendMessage"), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := t.httpc.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, res.Body)
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("telegram sendMessage: status %d", res.StatusCode)
	}
	return nil
}

// SendPhoto posts the captcha photo to the configured group/channel chat.
func (t *Telegram) SendPhoto(png []byte, caption string) error {
	return t.SendPhotoTo(t.chatID, png, caption)
}

// SendPhotoTo posts the captcha photo to a specific chat ID (the OCR human-
// fallback DM recipients). The recipient must have /started the bot first.
func (t *Telegram) SendPhotoTo(chatID string, png []byte, caption string) error {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("chat_id", chatID)
	mw.WriteField("caption", caption)
	fw, err := mw.CreateFormFile("photo", "captcha.png")
	if err != nil {
		return err
	}
	fw.Write(png)
	mw.Close()
	req, err := http.NewRequest(http.MethodPost, t.api("sendPhoto"), &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	res, err := t.httpc.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, res.Body)
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("telegram sendPhoto: status %d", res.StatusCode)
	}
	return nil
}

func (t *Telegram) getJSON(rawurl string) ([]byte, error) {
	res, err := t.httpc.Get(rawurl)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return io.ReadAll(res.Body)
}

// resolveContext ports resolveContext: getMe -> botID; getChat -> linkedChatId.
func (t *Telegram) resolveContext() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ctxResolved {
		return
	}
	t.ctxResolved = true
	if b, err := t.getJSON(t.api("getMe")); err == nil {
		var me struct {
			OK     bool `json:"ok"`
			Result struct {
				ID int64 `json:"id"`
			} `json:"result"`
		}
		if json.Unmarshal(b, &me) == nil && me.OK {
			t.botID = me.Result.ID
		}
	}
	if t.linkedChatID == "" {
		if b, err := t.getJSON(t.api("getChat") + "?chat_id=" + t.chatID); err == nil {
			var chat struct {
				OK     bool `json:"ok"`
				Result struct {
					LinkedChatID *int64 `json:"linked_chat_id"`
				} `json:"result"`
			}
			if json.Unmarshal(b, &chat) == nil && chat.OK && chat.Result.LinkedChatID != nil {
				t.linkedChatID = strconv.FormatInt(*chat.Result.LinkedChatID, 10)
			}
		}
	}
}

type tgSeed struct {
	Result []struct {
		UpdateID int64 `json:"update_id"`
	} `json:"result"`
}

// AwaitReply long-polls for a reply from the configured channel / linked chat.
func (t *Telegram) AwaitReply(ctx context.Context, timeout time.Duration) (string, error) {
	t.resolveContext()
	accept := map[string]bool{t.chatID: true}
	if t.linkedChatID != "" {
		accept[t.linkedChatID] = true
	}
	return t.awaitReplyLoop(ctx, timeout, accept)
}

// AwaitReplyChannelOr long-polls for a reply from the configured channel /
// linked discussion chat OR any of the extra chat IDs (the OCR fallback DMs).
// This lets anyone watching the channel answer a captcha while also accepting a
// private reply from the configured fallback recipients. Empty IDs are ignored.
func (t *Telegram) AwaitReplyChannelOr(ctx context.Context, timeout time.Duration, extra []string) (string, error) {
	t.resolveContext()
	accept := map[string]bool{}
	if t.chatID != "" {
		accept[t.chatID] = true
	}
	if t.linkedChatID != "" {
		accept[t.linkedChatID] = true
	}
	for _, id := range extra {
		if id != "" {
			accept[id] = true
		}
	}
	return t.awaitReplyLoop(ctx, timeout, accept)
}

func (t *Telegram) awaitReplyLoop(ctx context.Context, timeout time.Duration, accept map[string]bool) (string, error) {
	deadline := time.Now().Add(timeout)
	var offset int64
	if b, err := t.getJSON(t.api("getUpdates")); err == nil {
		var seed tgSeed
		if json.Unmarshal(b, &seed) == nil && len(seed.Result) > 0 {
			offset = seed.Result[len(seed.Result)-1].UpdateID + 1
		}
	}
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}
		b, err := t.getJSON(t.api("getUpdates") + "?timeout=20&offset=" + strconv.FormatInt(offset, 10))
		if err != nil {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Second):
			}
			continue
		}
		if text := extractReplyFrom(b, accept, t.chatID, t.botID); text != "" {
			return text, nil
		}
		var ups tgSeed
		if json.Unmarshal(b, &ups) == nil && len(ups.Result) > 0 {
			offset = ups.Result[len(ups.Result)-1].UpdateID + 1
		} else {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
	return "", fmt.Errorf("no captcha code received from Telegram within timeout")
}
