// Records expected.json from the TypeScript 0.26.0 CLI (src/ops.ts). Run from the repo root:
//   AGENT_CONFIG_TS=<ts repo> node internal/ops/testdata/oracle.ts internal/ops/testdata/scenarios.json internal/ops/testdata/expected.json
// AGENT_CONFIG_TS is the TypeScript repo root (default /home/dev/Projects/agent-config); it needs its dependencies (jsonc-parser) installed, so point it at a copy with node_modules when the original has none. Every scenario runs in a fresh mkdtemp HOME; nothing outside it is read or written.
import {
  chmodSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  readlinkSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, relative } from "node:path";

const [, , scenariosPath, out] = process.argv;

type FileSpec = { content: string; mode?: string };
type Scenario = {
  name: string;
  setup: { files?: Record<string, FileSpec>; dirs?: string[]; symlinks?: Record<string, string> };
  steps: Record<string, any>[];
};
const scenarios = JSON.parse(readFileSync(scenariosPath!, "utf8")) as Scenario[];

// The VARS reset of tests/helpers.ts: paths.ts then resolves everything under HOME.
const VARS = [
  "HOME",
  "XDG_STATE_HOME",
  "XDG_CONFIG_HOME",
  "CLAUDE_CONFIG_DIR",
  "CODEX_HOME",
  "PI_CODING_AGENT_DIR",
];
for (const v of VARS) delete process.env[v];

// paths.ts reads process.env on every call, so one import serves every scenario.
const TS_ROOT = process.env.AGENT_CONFIG_TS ?? "/home/dev/Projects/agent-config";
const { planOp, applyPlan, uninstall, planRemoval, loadManifest, opKey, recordKey } = await import(
  `${TS_ROOT}/src/ops.ts`
);
const { statePaths } = await import(`${TS_ROOT}/src/paths.ts`);

const STAMP = "\\d{4}-\\d{2}-\\d{2}T\\d{2}-\\d{2}-\\d{2}-\\d{3}Z";

const expected: Record<string, unknown> = {};
for (const sc of scenarios) {
  const home = mkdtempSync(join(tmpdir(), "ops-oracle-"));
  process.env.HOME = home;
  // Paths come out relative to HOME (~/x, $HOME) and the backup stamp as <stamp>. A backup
  // path holds the whole original path after its stamp, so that part reads <stamp>/~/x.
  const norm = (s: string) =>
    s
      .split(home)
      .join("\u0001")
      .replace(new RegExp(`(${STAMP})\u0001`, "g"), "$1/\u0001")
      .split("\u0001/")
      .join("~/")
      .split("\u0001")
      .join("$HOME")
      .replace(new RegExp(STAMP, "g"), "<stamp>");
  const put = (s: string) => s.split("$HOME").join(home);
  const abs = (p: string) => join(home, p);
  const write = (rel: string, content: string, mode?: string) => {
    mkdirSync(dirname(abs(rel)), { recursive: true });
    writeFileSync(abs(rel), put(content));
    if (mode) chmodSync(abs(rel), Number.parseInt(mode, 8));
  };

  for (const d of sc.setup.dirs ?? []) mkdirSync(abs(d), { recursive: true });
  for (const [rel, f] of Object.entries(sc.setup.files ?? {})) write(rel, f.content, f.mode);
  for (const [rel, target] of Object.entries(sc.setup.symlinks ?? {})) {
    mkdirSync(dirname(abs(rel)), { recursive: true });
    symlinkSync(put(target), abs(rel));
  }

  const manifestPath = statePaths().manifest;
  const tree = () => {
    const files: Record<string, { content: string; mode: string }> = {};
    const symlinks: Record<string, string> = {};
    const emptyDirs: string[] = [];
    const add = <T>(into: Record<string, T>, key: string, v: T) => {
      if (key in into) throw new Error(`${sc.name}: tree key collision on ${key}`);
      into[key] = v;
    };
    const walk = (dir: string) => {
      const entries = readdirSync(dir, { withFileTypes: true });
      if (entries.length === 0 && dir !== home) emptyDirs.push(norm(relative(home, dir)));
      for (const e of entries) {
        const p = join(dir, e.name);
        const key = norm(relative(home, p));
        if (e.isSymbolicLink()) add(symlinks, key, norm(readlinkSync(p)));
        else if (e.isDirectory()) walk(p);
        else if (p !== manifestPath) {
          const mode = (lstatSync(p).mode & 0o777).toString(8).padStart(4, "0");
          add(files, key, { content: norm(readFileSync(p, "utf8")), mode });
        }
      }
    };
    walk(home);
    const sortKeys = <T>(o: Record<string, T>) =>
      Object.fromEntries(Object.entries(o).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)));
    return { files: sortKeys(files), symlinks: sortKeys(symlinks), emptyDirs: emptyDirs.sort() };
  };
  const walkStrings = (v: unknown): unknown => {
    if (typeof v === "string") return norm(v);
    if (Array.isArray(v)) return v.map(walkStrings);
    if (v && typeof v === "object")
      return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, walkStrings(x)]));
    return v;
  };
  const manifest = () => {
    let text: string;
    try {
      text = readFileSync(manifestPath, "utf8");
    } catch {
      return null;
    }
    const data = JSON.parse(text);
    for (const r of data.records) if (r.version !== undefined) r.version = "<version>";
    // Member order is part of the manifest text, so record each record's key order.
    const recordKeys = data.records.map((r: any) => Object.keys(r));
    return { ...(walkStrings(data) as object), recordKeys };
  };

  // json-set value, pointer, requireParent and the json-hook event and matcher pass through the
  // spread unchanged: the scenario's JSON is the JS value TypeScript would build. A json-hook
  // command may hold $HOME like file content. An `expect` on a step is read by the Go test only.
  const toOp = (o: Record<string, any>) => ({
    ...o,
    path: abs(o.path),
    content: o.content === undefined ? undefined : put(o.content),
    ...(o.command === undefined ? {} : { command: put(o.command) }),
  });
  const filterOf = (spec: any) => (r: { path: string; runtime: string }) =>
    spec === true ||
    ((spec.path === undefined || r.path === abs(spec.path)) &&
      (spec.runtime === undefined || r.runtime === spec.runtime));
  const plannedOut = (plan: any[]) =>
    plan.map((p) => ({ path: norm(p.op.path), action: p.action, reason: norm(p.reason ?? "") }));

  const steps = [];
  for (const step of sc.steps) {
    const rec = { planned: [] as unknown[], notes: [] as string[], errors: 0, undo: [] as unknown[] };
    let kind = "";
    if (step.plan || step.plan_removals) {
      const records = loadManifest().records;
      // A step may carry both: the ops first, then the removals, or with removals_first the
      // removals first, the way buildPlan puts stale records before the ops.
      const plan: any[] = [];
      const removals: any[] = [];
      if (step.plan) {
        kind = step.dry ? "plan-dry" : "plan";
        const byKey = new Map(records.map((r: any) => [recordKey(r), r]));
        plan.push(...step.plan.map(toOp).map((op: any) => planOp(op, byKey.get(opKey(op)))));
      }
      if (step.plan_removals) {
        if (!step.plan) kind = "plan_removals";
        removals.push(...records.filter(filterOf(step.plan_removals)).map(planRemoval));
      }
      if (step.removals_first) plan.unshift(...removals);
      else plan.push(...removals);
      rec.planned = plannedOut(plan);
      if (!step.dry) {
        const res = applyPlan(plan);
        rec.notes = res.notes.map(norm);
        rec.errors = res.errors.length;
      }
    } else if (step.edit) {
      kind = "edit";
      for (const [rel, content] of Object.entries(step.edit as Record<string, string>)) {
        write(rel, content);
      }
    } else if (step.uninstall) {
      kind = step.uninstall.force ? "uninstall-force" : "uninstall";
      const results = uninstall(filterOf(step.uninstall), step.uninstall.force === true);
      rec.undo = results.map((r: any) => ({
        path: norm(r.record.path),
        outcome: r.outcome,
        note: norm(r.note ?? ""),
      }));
    }
    steps.push({ step: kind, ...rec, tree: tree(), manifest: manifest() });
  }
  expected[sc.name] = steps;
  rmSync(home, { recursive: true, force: true });
}
writeFileSync(out!, `${JSON.stringify(expected, null, 2)}\n`);
