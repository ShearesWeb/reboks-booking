import type { ReboksClient } from "../api/client.js";

export function calcTargetDate(
  windowDays: number,
  base?: Date
): Date {
  const d = base ? new Date(base) : new Date();
  d.setDate(d.getDate() + windowDays);
  d.setHours(0, 0, 0, 0);
  return d;
}

export function parseFireTime(time: string): {
  hours: number;
  minutes: number;
  seconds: number;
} {
  const [h, m, s] = time.split(":").map(Number);
  return { hours: h, minutes: m, seconds: s };
}

export function msUntil(target: Date, now?: Date): number {
  const diff = target.getTime() - (now ?? new Date()).getTime();
  return Math.max(0, diff);
}

export function buildFireTimestamp(fireTime: string): Date {
  const { hours, minutes, seconds } = parseFireTime(fireTime);
  const target = new Date();
  target.setHours(hours, minutes, seconds, 0);
  return target;
}

export async function waitUntil(
  target: Date,
  log: (msg: string) => void
): Promise<void> {
  const remaining = msUntil(target);
  if (remaining <= 0) {
    log("Fire time already passed — executing immediately");
    return;
  }

  log(
    `Waiting ${Math.round(remaining / 1000)}s until ${target.toLocaleTimeString()}`
  );

  if (remaining > 200) {
    await new Promise<void>((resolve) =>
      setTimeout(resolve, remaining - 200)
    );
  }

  // Busy-wait the final 200ms for precision
  while (Date.now() < target.getTime()) {
    // spin
  }
}

export function startKeepalive(
  client: ReboksClient,
  intervalSeconds: number,
  log: (msg: string) => void
): NodeJS.Timeout {
  return setInterval(async () => {
    try {
      await client.get("/home");
      log("Keepalive ping OK");
    } catch (e) {
      log(`Keepalive failed: ${e}`);
    }
  }, intervalSeconds * 1000);
}
