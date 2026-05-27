import "dotenv/config";
import { createSupabaseWriter, type AggregatedBooking } from "./src/db/supabase.js";

const sampleBookings: AggregatedBooking[] = [
  {
    booked_date: "2026-05-26",
    venue: "RVRC Multi-Purpose Hall",
    sub_venue: "RVRC MPH Court 1",
    activity: "Badminton",
    time_from: "18:00:00",
    time_to: "20:00:00",
    type: "reboks",
    remark: "Weekly practice",
  },
  {
    booked_date: "2026-05-26",
    venue: "RVRC Multi-Purpose Hall",
    sub_venue: "RVRC MPH Court 2",
    activity: "Badminton",
    time_from: "19:00:00",
    time_to: "21:00:00",
    type: "reboks",
    remark: "Weekly practice",
  },
  {
    booked_date: "2026-05-27",
    venue: "Eusoff Hall Tennis Court",
    sub_venue: "Eusoff Tennis Court 1",
    activity: "Tennis",
    time_from: "08:00:00",
    time_to: "10:00:00",
    type: "reboks",
    remark: "Morning session",
  },
  {
    booked_date: "2026-05-28",
    venue: "Temasek Hall Gym",
    sub_venue: "Temasek Gym Room A",
    activity: "Gym",
    time_from: "17:00:00",
    time_to: "19:00:00",
    type: "reboks",
    remark: "Workout",
  },
  {
    booked_date: "2026-05-29",
    venue: "Kent Ridge Swimming Pool",
    sub_venue: "KR Pool Lane 3",
    activity: "Swimming",
    time_from: "07:00:00",
    time_to: "08:00:00",
    type: "reboks",
    remark: "Lap swim",
  },
];

async function main() {
  const writer = createSupabaseWriter();
  if (!writer) {
    console.error("SUPABASE_URL and SUPABASE_SERVICE_KEY must be set in .env");
    process.exit(1);
  }

  console.log(`Inserting ${sampleBookings.length} sample records into facilities...`);
  const ok = await writer.writeBookings(sampleBookings);

  if (ok) {
    console.log("Done — all records inserted successfully.");
  } else {
    console.error("Insert failed.");
    process.exit(1);
  }
}

main();
