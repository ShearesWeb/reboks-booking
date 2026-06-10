const BASE = "https://api.telegram.org";

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

// Telegram's service account id: it authors the auto-forwarded copy of a channel
// post that lands in the channel's linked discussion group. Never a real reply.
const TELEGRAM_SERVICE_ID = 777000;

export function escapeHtml(s: string): string {
  return s
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;");
}

// Which chats/messages count as a captcha reply. A channel cannot deliver a
// human reply as `message` at the channel id. Two real reply routes exist:
//   1. "Comment" button → a `message` in the linked DISCUSSION GROUP, or
//   2. Reply INSIDE the channel → a `channel_post` at the channel id.
// (Plain groups/DMs use route 1's `message` at the configured chat id.) So we
// scan message + edited_message + channel_post + edited_channel_post, accept
// BOTH chat ids, and reject the noise:
//   - is_automatic_forward: the channel post Telegram mirrors into the group
//   - from.id === 777000:   the service account that authors those mirrors
//   - sender_chat === channel: anything posted AS the channel (its group echo)
//   - from.id === botId:     our own messages
// NOTES: (a) a human commenting anonymously shows from.is_bot=true /
// from.username="GroupAnonymousBot" with sender_chat = the GROUP — so we must
// NOT filter on is_bot or on the mere presence of sender_chat. (b) The bot never
// receives updates for its OWN channel posts, so scanning channel_post can't
// re-read the bot's own prompt/echo (verified live).
export interface ReplyMatch {
  channelId: string;
  linkedChatId?: string | null;
  botId?: number | null;
}

export function extractReplyText(updates: any, match: ReplyMatch): string | null {
  const accept = new Set<string>([String(match.channelId)]);
  if (match.linkedChatId) accept.add(String(match.linkedChatId));
  const results = updates?.result ?? [];
  for (let i = results.length - 1; i >= 0; i--) {
    const u = results[i];
    const msg =
      u?.message ?? u?.edited_message ?? u?.channel_post ?? u?.edited_channel_post;
    if (!msg || typeof msg.text !== "string") continue;
    if (!accept.has(String(msg.chat?.id))) continue;
    if (msg.is_automatic_forward === true) continue;
    if (msg.from?.id === TELEGRAM_SERVICE_ID) continue;
    if (String(msg.sender_chat?.id) === String(match.channelId)) continue;
    if (match.botId != null && msg.from?.id === match.botId) continue;
    return msg.text.trim();
  }
  return null;
}

export class Telegram {
  private botToken: string;
  private chatId: string;
  private linkedChatId: string | null;
  private botId: number | null = null;
  private contextResolved = false;

  constructor(botToken: string, chatId: string, linkedChatId?: string | null) {
    this.botToken = botToken;
    this.chatId = chatId;
    this.linkedChatId = linkedChatId ?? null;
  }

  async send(text: string): Promise<boolean> {
    try {
      const res = await fetch(`${BASE}/bot${this.botToken}/sendMessage`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          chat_id: this.chatId,
          text,
          parse_mode: "HTML",
          disable_web_page_preview: true,
        }),
      });
      if (!res.ok) {
        const body = await res.text();
        console.error(`Telegram send failed: ${res.status} ${body}`);
      }
      return res.ok;
    } catch (err) {
      console.error(`Telegram send error: ${err}`);
      return false;
    }
  }

  async sendPhoto(image: Uint8Array, caption: string): Promise<boolean> {
    try {
      const form = new FormData();
      form.append("chat_id", this.chatId);
      form.append("caption", caption);
      form.append("photo", new Blob([image as BlobPart]), "captcha.png");
      const res = await fetch(`${BASE}/bot${this.botToken}/sendPhoto`, {
        method: "POST",
        body: form,
      });
      if (!res.ok) console.error(`Telegram sendPhoto failed: ${res.status} ${await res.text()}`);
      return res.ok;
    } catch (err) {
      console.error(`Telegram sendPhoto error: ${err}`);
      return false;
    }
  }

  // Resolve, once, the bot's own id (to skip our own messages) and the chat's
  // linked discussion group id (where channel comments actually land). Without
  // the linked id a channel's comments are invisible — this is the crux of the
  // captcha-reply fix. A constructor-supplied / env id wins; otherwise getChat.
  private async resolveContext(log?: (m: string) => void): Promise<void> {
    if (this.contextResolved) return;
    this.contextResolved = true;
    try {
      const me = await (await fetch(`${BASE}/bot${this.botToken}/getMe`)).json();
      if (me?.ok) this.botId = me.result.id;
    } catch (err) {
      console.error(`Telegram getMe error: ${err}`);
    }
    if (this.linkedChatId == null) {
      try {
        const chat = await (
          await fetch(`${BASE}/bot${this.botToken}/getChat?chat_id=${encodeURIComponent(this.chatId)}`)
        ).json();
        if (chat?.ok && chat.result?.linked_chat_id != null) {
          this.linkedChatId = String(chat.result.linked_chat_id);
        }
      } catch (err) {
        console.error(`Telegram getChat error: ${err}`);
      }
    }
    const kind = this.linkedChatId ? `channel→group ${this.linkedChatId}` : "direct chat";
    log?.(`Telegram reply context: chat ${this.chatId} (${kind}); bot id ${this.botId ?? "?"}`);
    if (!this.linkedChatId) {
      log?.(
        "WARN: no linked discussion group resolved — if TELEGRAM_CHAT_ID is a channel with comments, replies will NOT be read. Set TELEGRAM_LINKED_CHAT_ID.",
      );
    }
  }

  private match(): ReplyMatch {
    return { channelId: this.chatId, linkedChatId: this.linkedChatId, botId: this.botId };
  }

  // Long-polls getUpdates until a captcha reply from an accepted chat arrives or
  // timeout. Accepts replies in the linked discussion group (channel comments),
  // not just the configured chat — see extractReplyText.
  async awaitReply(timeoutMs: number, log?: (m: string) => void): Promise<string | null> {
    await this.resolveContext(log);
    const deadline = Date.now() + timeoutMs;
    let offset = 0;
    // Skip backlog: take the current max update_id as the starting offset.
    try {
      const seed = await (await fetch(`${BASE}/bot${this.botToken}/getUpdates`)).json();
      const seen = seed?.result ?? [];
      if (seen.length) offset = seen[seen.length - 1].update_id + 1;
    } catch (err) {
      console.error(`Telegram awaitReply seed error: ${err}`);
    }
    while (Date.now() < deadline) {
      try {
        const res = await fetch(
          `${BASE}/bot${this.botToken}/getUpdates?timeout=20&offset=${offset}`,
        );
        const updates = await res.json();
        const text = extractReplyText(updates, this.match());
        if (text) return text;
        const results = updates?.result ?? [];
        if (results.length) offset = results[results.length - 1].update_id + 1;
        if (!results.length) await sleep(500);
      } catch (err) {
        console.error(`Telegram awaitReply error: ${err}`);
        await sleep(1000);
      }
    }
    return null;
  }
}

export function createTelegram(): Telegram | null {
  const token = process.env.TELEGRAM_BOT_TOKEN;
  const chatId = process.env.TELEGRAM_CHAT_ID;
  if (!token || !chatId) return null;
  const linked = process.env.TELEGRAM_LINKED_CHAT_ID || null;
  return new Telegram(token, chatId, linked);
}
