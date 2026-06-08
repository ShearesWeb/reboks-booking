import { z } from "zod";

const BookingSchema = z.object({
  activity: z.string().min(1),
  venue: z.string().min(1),
  sub_venue: z.string().min(1),
  hours: z.array(z.string().regex(/^\d{1,2}:\d{2}$/)).min(1),
  remark: z.string().min(1),
});

const WaveSchema = z.object({
  name: z.string().min(1),
  bookings: z.array(BookingSchema).min(1),
});

const SettingsSchema = z.object({
  booking_window_days: z.number().int().positive(),
  booking_range_days: z.number().int().positive(),
  fire_time: z.string().regex(/^\d{2}:\d{2}:\d{2}$/),
  pre_warm_minutes: z.number().int().positive(),
  keepalive_interval_seconds: z.number().int().positive(),
  // Max concurrent fire-time searches. Low values avoid tripping the search
  // rate-limit captcha; add-to-cart is never throttled. Default 3.
  search_concurrency: z.number().int().positive().default(3),
  group_sid: z.string().min(1),
  group_one: z.string().min(1),
  group_two: z.string().min(1),
});

export const ConfigSchema = z.object({
  settings: SettingsSchema,
  waves: z.array(WaveSchema).min(1),
});

export type Config = z.infer<typeof ConfigSchema>;
export type Settings = z.infer<typeof SettingsSchema>;
export type Wave = z.infer<typeof WaveSchema>;
export type Booking = z.infer<typeof BookingSchema>;
