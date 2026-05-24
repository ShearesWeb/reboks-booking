const BASE_URL =
  "https://reboks.nus.edu.sg/nus_public_web/public/index.php";

export type Cookies = Record<string, string>;

export class ReboksClient {
  private cookies: Cookies;
  csrf = "";

  constructor(cookies: Cookies) {
    this.cookies = { ...cookies };
  }

  cookieHeader(): string {
    return Object.entries(this.cookies)
      .map(([k, v]) => `${k}=${v}`)
      .join("; ");
  }

  url(path: string): string {
    return `${BASE_URL}${path}`;
  }

  setCsrf(token: string): void {
    this.csrf = token;
  }

  extractCsrfFromHtml(html: string): void {
    const match = html.match(
      /name="csrf_test_name"\s+value="([^"]+)"/
    );
    if (match) {
      this.csrf = match[1];
    }
  }

  async get(path: string): Promise<Response> {
    return fetch(this.url(path), {
      headers: { Cookie: this.cookieHeader() },
      redirect: "follow",
    });
  }

  async getHtml(path: string): Promise<string> {
    const res = await this.get(path);
    const html = await res.text();
    this.extractCsrfFromHtml(html);
    return html;
  }

  async getJson<T>(path: string): Promise<T> {
    const res = await this.get(path);
    return res.json() as Promise<T>;
  }

  async post(
    path: string,
    body: Record<string, string>
  ): Promise<Response> {
    return fetch(this.url(path), {
      method: "POST",
      headers: {
        Cookie: this.cookieHeader(),
        "Content-Type": "application/x-www-form-urlencoded",
      },
      body: new URLSearchParams(body).toString(),
      redirect: "follow",
    });
  }

  async getFullUrl(fullUrl: string): Promise<Response> {
    return fetch(fullUrl, {
      headers: { Cookie: this.cookieHeader() },
      redirect: "follow",
    });
  }
}
