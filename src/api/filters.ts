import type { ReboksClient } from "./client.js";
import type { Booking, Settings } from "../config/schema.js";

interface FilterItem {
  id: string;
  name: string;
}

interface CategoryItem {
  category_id: string;
  category_name: string;
}

interface ActivityItem {
  activity_id: string;
  name: string;
}

interface VenueItem {
  venue_id: string;
  name: string;
}

interface VenuesResponse {
  venues: VenueItem[];
  max_date?: string;
}

interface CategoriesResponse {
  categories: CategoryItem[];
}

interface ActivitiesResponse {
  activities: ActivityItem[];
}

export interface ResolvedBooking {
  activityId: string;
  venueId: string;
  subVenueId: string;
  hours: string[];
  remark: string;
  originalName: string;
}

export interface ResolvedFilters {
  groupOneId: string;
  groupTwoId: string;
  bookings: ResolvedBooking[];
  maxDate: string;
}

export function findByName(
  items: FilterItem[],
  name: string
): FilterItem {
  const found = items.find(
    (i) => i.name.trim() === name.trim()
  );
  if (!found) {
    const available = items.map((i) => `"${i.name.trim()}"`).join(", ");
    throw new Error(
      `Filter not found: "${name}". Available: ${available}`
    );
  }
  return found;
}

export async function resolveGroupOneId(
  _client: ReboksClient,
  _name: string
): Promise<string> {
  const knownGroups: Record<string, string> = {
    "NUS Halls & Residential Colleges": "94",
  };
  const id = knownGroups[_name.trim()];
  if (!id) {
    throw new Error(
      `Unknown group_one: "${_name}". Known: ${Object.keys(knownGroups).join(", ")}`
    );
  }
  return id;
}

// Resolve only the two group-filter IDs (no per-booking work) — needed to build
// search URLs at fire time.
export async function resolveGroups(
  client: ReboksClient,
  settings: Settings,
): Promise<{ groupOneId: string; groupTwoId: string }> {
  const groupOneId = await resolveGroupOneId(client, settings.group_one);
  const categoriesRes = await client.getJson<CategoriesResponse>(
    `/facilities/ajax/getGroupFilterLevelTwoByFilterOne/${groupOneId}`
  );
  const categoryItems: FilterItem[] = categoriesRes.categories.map(
    (c) => ({ id: c.category_id, name: c.category_name })
  );
  const groupTwo = findByName(categoryItems, settings.group_two);
  return { groupOneId, groupTwoId: groupTwo.id };
}

export async function resolveFilters(
  client: ReboksClient,
  settings: Settings,
  bookings: Booking[]
): Promise<ResolvedFilters> {
  const groupOneId = await resolveGroupOneId(client, settings.group_one);

  const categoriesRes =
    await client.getJson<CategoriesResponse>(
      `/facilities/ajax/getGroupFilterLevelTwoByFilterOne/${groupOneId}`
    );
  const categoryItems: FilterItem[] = categoriesRes.categories.map(
    (c) => ({ id: c.category_id, name: c.category_name })
  );
  const groupTwo = findByName(categoryItems, settings.group_two);

  const activitiesRes =
    await client.getJson<ActivitiesResponse>(
      `/facilities/ajax/getGroupActivityByFilterTwo/${groupTwo.id}`
    );
  const activityItems: FilterItem[] = activitiesRes.activities.map(
    (a) => ({ id: a.activity_id, name: a.name })
  );

  let maxDate = "";
  const resolved: ResolvedBooking[] = [];

  for (const booking of bookings) {
    const activity = findByName(activityItems, booking.activity);

    const venuesRes = await client.getJson<VenuesResponse>(
      `/ajax/getVenues/${activity.id}`
    );
    if (venuesRes.max_date && !maxDate) {
      maxDate = venuesRes.max_date;
    }
    const venueItems: FilterItem[] = venuesRes.venues.map((v) => ({
      id: v.venue_id,
      name: v.name,
    }));
    const venue = findByName(venueItems, booking.venue);

    const subVenuesRes = await client.getJson<VenuesResponse>(
      `/facilities/ajax/getSubvenueVenue/${venue.id}/${activity.id}`
    );
    const subVenueItems: FilterItem[] = subVenuesRes.venues.map(
      (v) => ({ id: v.venue_id, name: v.name })
    );
    const subVenue = findByName(subVenueItems, booking.sub_venue);

    resolved.push({
      activityId: activity.id,
      venueId: venue.id,
      subVenueId: subVenue.id,
      hours: booking.hours,
      remark: booking.remark,
      originalName: `${booking.activity} @ ${booking.venue} / ${booking.sub_venue}`,
    });
  }

  return {
    groupOneId,
    groupTwoId: groupTwo.id,
    bookings: resolved,
    maxDate,
  };
}
