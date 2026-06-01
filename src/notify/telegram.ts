const BASE = "https://api.telegram.org";

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

export function extractReplyText(updates: any, chatId: string): string | null {
  const results = updates?.result ?? [];
  for (let i = results.length - 1; i >= 0; i--) {
    const msg = results[i]?.message;
    if (msg && String(msg.chat?.id) === String(chatId) && typeof msg.text === "string") {
      return msg.text.trim();
    }
  }
  return null;
}

export class Telegram {
  private botToken: string;
  private chatId: string;

  constructor(botToken: string, chatId: string) {
    this.botToken = botToken;
    this.chatId = chatId;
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

  // Long-polls getUpdates until a message from this chat arrives or timeout.
  async awaitReply(timeoutMs: number): Promise<string | null> {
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
        const text = extractReplyText(updates, this.chatId);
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
  return new Telegram(token, chatId);
}
