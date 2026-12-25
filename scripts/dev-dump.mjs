// Read the source only from the private file. Never put its password in
// process arguments, Compose configuration or the application environment.
import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { parseEnv } from "node:util";

const [, , file, image, network] = process.argv;
const { DEV_SOURCE_DATABASE_URL: value } = parseEnv(readFileSync(file, "utf8"));
const url = URL.parse(value);
if (!url || !["postgres:", "postgresql:"].includes(url.protocol) ||
    !url.hostname || url.pathname.length < 2 || !url.username || !url.password || url.hash ||
    [...url.searchParams.keys()].some(key => !["sslmode", "require_auth"].includes(key))) {
    console.error("Set DEV_SOURCE_DATABASE_URL in .env.dev with a PostgreSQL login, host and database.");
    process.exit(1);
}
const password = decodeURIComponent(url.password);
url.password = "";
const result = spawnSync("docker", [
    "run", "--rm", "--network", network, "--env", "PGPASSWORD",
    "--env", "PGCONNECT_TIMEOUT=15", "--env", "PGOPTIONS=-c default_transaction_read_only=on", image,
    "pg_dump", "--no-password", "--role=shadetree_owner", "--format=custom",
    "--lock-wait-timeout=1min", "--exclude-table-data=public.api_tokens",
    "--exclude-table-data=public.sessions", "--exclude-table-data=public.provisioning_tokens",
    "--dbname", url.href,
], { stdio: "inherit", env: { ...process.env, PGPASSWORD: password } });
if (result.status !== 0) {
    console.error("Source dump failed. The local workshop was not replaced.");
    process.exit(1);
}
