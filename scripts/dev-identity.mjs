// Validate before copying any data. Never evaluate the private file as shell code.
import { readFileSync } from "node:fs";
import { parseEnv } from "node:util";

const file = parseEnv(readFileSync(process.argv[2], "utf8"));
const name = process.env.DEV_WORKSHOP_NAME ?? file.DEV_WORKSHOP_NAME;
const color = process.env.DEV_ACCENT_COLOR ?? file.DEV_ACCENT_COLOR;

// Match site.Settings.Validate, including its Unicode character limit.
if (name && (name.trim() !== name || /\p{Cc}/u.test(name) || [...name].length > 256)) {
    console.error("DEV_WORKSHOP_NAME must be at most 256 characters without surrounding spaces or control characters.");
    process.exit(1);
}
if (color && !/^#[0-9a-fA-F]{6}$/.test(color)) {
    console.error("DEV_ACCENT_COLOR must be a quoted '#RRGGBB' value in .env.dev.");
    process.exit(1);
}
console.log(JSON.stringify({ name: name || undefined, accent_color: color?.toLowerCase() || undefined }));
