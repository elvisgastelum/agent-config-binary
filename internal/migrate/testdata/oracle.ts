// Records expected.json from the TypeScript 0.26.0 CLI (src/migrate.ts). Run from the repo root:
//   node internal/migrate/testdata/oracle.ts internal/migrate/testdata/scenarios.json internal/migrate/testdata/expected.json
import { mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, relative } from "node:path";

const [, , scenariosPath, out] = process.argv;
const scenarios = JSON.parse(readFileSync(scenariosPath!, "utf8")) as {
  name: string;
  runs: number;
  files: Record<string, string>;
  dirs: string[];
}[];

// paths.ts reads process.env on every call, so one import serves every scenario.
const { migrateLegacyLayout } = await import("/home/dev/Projects/agent-config/src/migrate.ts");

function walk(root: string, dir: string, files: Record<string, string>, empty: string[]) {
  const entries = readdirSync(dir, { withFileTypes: true });
  if (entries.length === 0 && dir !== root) empty.push(relative(root, dir));
  for (const e of entries) {
    const p = join(dir, e.name);
    if (e.isDirectory()) walk(root, p, files, empty);
    else files[relative(root, p)] = readFileSync(p, "utf8");
  }
}

const expected: Record<string, unknown> = {};
for (const sc of scenarios) {
  const home = mkdtempSync(join(tmpdir(), "migrate-oracle-"));
  const sub = (s: string) => s.split(home).join("{{HOME}}");
  const put = (s: string) => s.split("{{HOME}}").join(home);
  for (const k of Object.keys(process.env)) if (k.startsWith("XDG_")) delete process.env[k];
  delete process.env.CLAUDE_CONFIG_DIR;
  process.env.HOME = home;
  for (const [rel, content] of Object.entries(sc.files)) {
    mkdirSync(dirname(join(home, rel)), { recursive: true });
    writeFileSync(join(home, rel), put(content));
  }
  for (const d of sc.dirs) mkdirSync(join(home, d), { recursive: true });
  const results = [];
  for (let i = 0; i < sc.runs; i++) {
    const r = migrateLegacyLayout();
    results.push({ moved: r.moved.map(sub), warnings: r.warnings.map(sub) });
  }
  const files: Record<string, string> = {};
  const empty: string[] = [];
  walk(home, home, files, empty);
  const sorted: Record<string, string> = {};
  for (const k of Object.keys(files).sort()) sorted[k] = sub(files[k]!);
  expected[sc.name] = { results, files: sorted, emptyDirs: empty.sort() };
  rmSync(home, { recursive: true, force: true });
}
writeFileSync(out!, `${JSON.stringify(expected, null, 2)}\n`);
