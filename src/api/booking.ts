import type { ReboksClient } from "./client.js";

const GROUP_BOOKING_PATH = "/facilities/group_booking";

export interface SearchParams {
  csrf: string;
  groupOneId: string;
  groupTwoId: string;
  activityId: string;
  venueId: string;
  subVenueId: string;
  dateFrom: string;
  dateTo: string;
}

export interface AddToCartParams {
  csrf: string;
  result: string;
  params: string;
}

export interface SlotInfo {
  result: string;
  params: string;
  hour: string;
}

export function formatDate(date: Date): string {
  const days = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
  const months = [
    "Jan", "Feb", "Mar", "Apr", "May", "Jun",
    "Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
  ];
  const day = days[date.getDay()];
  const dd = String(date.getDate()).padStart(2, "0");
  const mon = months[date.getMonth()];
  const yyyy = date.getFullYear();
  return `${day}, ${dd} ${mon} ${yyyy}`;
}

export function buildSearchUrl(p: SearchParams): string {
  const params = new URLSearchParams({
    csrf_test_name: p.csrf,
    group_filter_one: p.groupOneId,
    group_filter_two: p.groupTwoId,
    group_activity_filter: p.activityId,
    group_venue_filter: p.venueId,
    group_subvenue_filter: p.subVenueId,
    day_filter: "",
    date_filter_from: p.dateFrom,
    date_filter_to: p.dateTo,
    time_filter_from: "",
    time_filter_to: "",
    search: "Search",
  });
  return `${GROUP_BOOKING_PATH}?${params.toString()}`;
}

export function buildAddToCartUrl(p: AddToCartParams): string {
  const params = new URLSearchParams({
    csrf_test_name: p.csrf,
    table_exclusive_length: "10",
    add_cart: "Add to shopping cart",
    result: p.result,
    params: p.params,
  });
  return `${GROUP_BOOKING_PATH}?${params.toString()}`;
}

export function parseSearchResults(html: string): SlotInfo[] {
  const slots: SlotInfo[] = [];

  // Look for table rows with booking data
  const rowPattern =
    /<tr[^>]*>[\s\S]*?<input[^>]*name="result"[^>]*value="([^"]*)"[^>]*>[\s\S]*?<input[^>]*name="params"[^>]*value="([^"]*)"[^>]*>[\s\S]*?(\d{1,2}:\d{2}\s*(?:AM|PM|am|pm)?)/g;

  let match;
  while ((match = rowPattern.exec(html)) !== null) {
    slots.push({
      result: match[1],
      params: match[2],
      hour: match[3].trim(),
    });
  }

  // Fallback: look for any checkbox-like patterns with pipe-delimited values
  if (slots.length === 0) {
    const checkboxPattern =
      /value="(\d+(?:\|\d+)*)"[^>]*data-params="([^"]*)"[^>]*data-time="([^"]*)"/g;
    while ((match = checkboxPattern.exec(html)) !== null) {
      slots.push({
        result: match[1],
        params: match[2],
        hour: match[3].trim(),
      });
    }
  }

  return slots;
}

export async function search(
  client: ReboksClient,
  params: SearchParams
): Promise<{ html: string; slots: SlotInfo[] }> {
  const searchPath = buildSearchUrl(params);
  const html = await client.getHtml(searchPath);
  const slots = parseSearchResults(html);
  return { html, slots };
}

export async function addToCart(
  client: ReboksClient,
  params: AddToCartParams
): Promise<boolean> {
  const cartPath = buildAddToCartUrl(params);
  const res = await client.get(cartPath);
  return res.ok;
}

export async function checkout(
  client: ReboksClient,
  remark: string
): Promise<{ success: boolean; url: string }> {
  const res = await client.post("/cart", {
    csrf_test_name: client.csrf,
    remark,
    pay: "SUBMIT NOW",
  });
  const finalUrl = res.url;
  const success = finalUrl.includes("/cart/success");
  return { success, url: finalUrl };
}
