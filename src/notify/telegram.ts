const BASE = "https://api.telegram.org";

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
}

export function createTelegram(): Telegram | null {
  const token = process.env.TELEGRAM_BOT_TOKEN;
  const chatId = process.env.TELEGRAM_CHAT_ID;
  if (!token || !chatId) return null;
  return new Telegram(token, chatId);
}
