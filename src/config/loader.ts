import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import yaml from "js-yaml";
import { ConfigSchema, type Config } from "./schema.js";

const __dirname = dirname(fileURLToPath(import.meta.url));

export function loadConfig(path?: string): Config {
  const configPath = path ?? resolve(__dirname, "bookings.yaml");
  const raw = readFileSync(configPath, "utf-8");
  const parsed = yaml.load(raw);
  const result = ConfigSchema.safeParse(parsed);
  if (!result.success) {
    const errors = result.error.issues
      .map((i) => `  ${i.path.join(".")}: ${i.message}`)
      .join("\n");
    throw new Error(`Invalid config:\n${errors}`);
  }
  return result.data;
}
