const BASE_URL =
  "https://reboks.nus.edu.sg/nus_public_web/public/index.php";

export type Cookies = Record<string, string>;

export class ReboksClient {
  private cookies: Cookies;
  csrf = "";

  constructor(cookies: Cookies) {
    this.cookies = { ...cookies };
  }

  private updateCookies(res: Response): void {
    const setCookies = res.headers.getSetCookie?.() ?? [];
    for (const sc of setCookies) {
      const parts = sc.split(";")[0];
      const eqIdx = parts.indexOf("=");
      if (eqIdx > 0) {
        const name = parts.substring(0, eqIdx).trim();
        const value = parts.substring(eqIdx + 1).trim();
        this.cookies[name] = value;
      }
    }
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
    const res = await fetch(this.url(path), {
      headers: { Cookie: this.cookieHeader() },
      redirect: "follow",
    });
    this.updateCookies(res);
    return res;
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
    const res = await fetch(this.url(path), {
      method: "POST",
      headers: {
        Cookie: this.cookieHeader(),
        "Content-Type": "application/x-www-form-urlencoded",
      },
      body: new URLSearchParams(body).toString(),
      redirect: "follow",
    });
    this.updateCookies(res);
    return res;
  }

  async postHtml(
    path: string,
    body: Record<string, string>
  ): Promise<string> {
    const res = await this.post(path, body);
    const html = await res.text();
    this.extractCsrfFromHtml(html);
    return html;
  }

  async postFollowRedirect(
    path: string,
    body: Record<string, string>
  ): Promise<Response> {
    let res = await fetch(this.url(path), {
      method: "POST",
      headers: {
        Cookie: this.cookieHeader(),
        "Content-Type": "application/x-www-form-urlencoded",
      },
      body: new URLSearchParams(body).toString(),
      redirect: "manual",
    });
    this.updateCookies(res);

    let redirects = 0;
    while (
      (res.status === 301 || res.status === 302 || res.status === 303) &&
      redirects < 5
    ) {
      const location = res.headers.get("location");
      if (!location) break;
      const target = new URL(location, res.url || this.url(path)).href;
      res = await fetch(target, {
        headers: { Cookie: this.cookieHeader() },
        redirect: "manual",
      });
      this.updateCookies(res);
      redirects++;
    }
    return res;
  }

  async getFullUrl(fullUrl: string): Promise<Response> {
    const res = await fetch(fullUrl, {
      headers: { Cookie: this.cookieHeader() },
      redirect: "follow",
    });
    this.updateCookies(res);
    return res;
  }
}
