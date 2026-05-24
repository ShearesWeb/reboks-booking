import { writeFileSync } from "node:fs";
import { resolve } from "node:path";
import type { ReboksClient } from "../api/client.js";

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
  short_name?: string;
}

interface CategoriesResponse {
  categories: CategoryItem[];
}

interface ActivitiesResponse {
  activities: ActivityItem[];
}

interface VenuesResponse {
  venues: VenueItem[];
  max_date?: string;
}

const KNOWN_GROUP_ONES: Record<string, string> = {
  "94": "NUS Halls & Residential Colleges",
};

export async function syncCatalog(
  client: ReboksClient,
  outputPath?: string
): Promise<string> {
  const lines: string[] = [
    "# REBOKS Venue Catalog",
    `_Auto-generated on ${new Date().toISOString().split("T")[0]}_`,
    "",
    "> Use these exact names in your \`config/bookings.yaml\`.",
    "",
  ];

  for (const [groupOneId, groupOneName] of Object.entries(KNOWN_GROUP_ONES)) {
    lines.push(`## ${groupOneName} (ID: ${groupOneId})`);
    lines.push("");

    const catRes = await client.getJson<CategoriesResponse>(
      `/facilities/ajax/getGroupFilterLevelTwoByFilterOne/${groupOneId}`
    );

    for (const cat of catRes.categories) {
      lines.push(`### ${cat.category_name} (ID: ${cat.category_id})`);
      lines.push("");

      const actRes = await client.getJson<ActivitiesResponse>(
        `/facilities/ajax/getGroupActivityByFilterTwo/${cat.category_id}`
      );

      for (const act of actRes.activities) {
        lines.push(
          `#### ${act.name.trim()} (ID: ${act.activity_id})`
        );

        const venRes = await client.getJson<VenuesResponse>(
          `/ajax/getVenues/${act.activity_id}`
        );

        if (venRes.max_date) {
          lines.push(
            `- _Max booking date: ${venRes.max_date}_`
          );
        }

        for (const ven of venRes.venues) {
          lines.push(`- **${ven.name}** (ID: ${ven.venue_id})`);

          const subRes = await client.getJson<VenuesResponse>(
            `/facilities/ajax/getSubvenueVenue/${ven.venue_id}/${act.activity_id}`
          );

          for (const sub of subRes.venues) {
            lines.push(`  - ${sub.name} (ID: ${sub.venue_id})`);
          }
        }
        lines.push("");
      }
    }
  }

  const content = lines.join("\n");
  const outPath = outputPath ?? resolve(process.cwd(), "docs/catalog.md");
  writeFileSync(outPath, content, "utf-8");
  return outPath;
}
