// Regenerates planning.json from the TypeScript reference CLI (its deps must be installed). The
// skill text is stored once per runtime as a template with @@FAST@@, @@BALANCED@@ and @@DEEP@@
// in place of the models, and an op content that holds a template or a planner body is stored as
// parts, so the file stays small:
//   node internal/items/planning/testdata/gen.mjs /path/to/agent-config > internal/items/planning/testdata/planning.json
import { mkdirSync } from "node:fs";

const root = process.argv[2];
// Fixed environment, so the ops name the same paths the Go test builds from HOME alone.
for (const key of ["XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "PI_CODING_AGENT_DIR"]) {
  delete process.env[key];
}
const HOME = "/home/fixture";
const PROJECT = "/tmp/agent-config-planning-fixture/proj";
process.env.HOME = HOME;
mkdirSync(PROJECT, { recursive: true });

const planning = await import(`${root}/src/planning.ts`);
const cont = await import(`${root}/src/continue.ts`);
const catalog = await import(`${root}/src/catalog.ts`);
const config = await import(`${root}/src/config.ts`);
const tiers = await import(`${root}/src/tiers.ts`);

const constants = {};
for (const [key, value] of Object.entries(planning)) {
  if (typeof value === "string") constants[key] = value;
}

// The Go port names the guard hook, not its script file.
constants.PLANNING_GUARD_NAME = constants.PLANNING_GUARD_FILE.replace(/\.mjs$/, "");
delete constants.PLANNING_GUARD_FILE;

const modelSets = [
  { fast: "fast-model", balanced: "balanced-model", deep: "deep-model" },
  { fast: "claude-haiku-5-5", balanced: "claude-sonnet-5-5", deep: "gpt-5.5, high effort" },
];

// A custom tier map: a model on two rungs, the deep rung inheriting the session model.
const customTiers = {
  fast: { model: "m-fast", effort: "low" },
  balanced: { model: "m-balanced", effort: "medium" },
  deep: { model: "", effort: "high" },
};

// planningMarkdown per runtime with sentinel models: the template every skill text expands from.
const SENTINELS = { fast: "@@FAST@@", balanced: "@@BALANCED@@", deep: "@@DEEP@@" };
const expand = (tpl, models) =>
  tpl.replaceAll(SENTINELS.fast, models.fast).replaceAll(SENTINELS.balanced, models.balanced).replaceAll(SENTINELS.deep, models.deep);
const templates = Object.fromEntries(tiers.RUNTIMES.map((runtime) => [runtime, planning.planningMarkdown(runtime, SENTINELS)]));
for (const runtime of tiers.RUNTIMES) {
  for (const models of modelSets) {
    if (expand(templates[runtime], models) !== planning.planningMarkdown(runtime, models)) throw new Error(`template for ${runtime} does not expand`);
  }
}
const escapeRe = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
// One regex per runtime template: the literal text between sentinels, models captured (a repeat must match its first capture).
const templateRegex = Object.fromEntries(Object.entries(templates).map(([runtime, tpl]) => {
  const seen = new Set();
  const source = tpl.split(/(@@FAST@@|@@BALANCED@@|@@DEEP@@)/).map((piece, i) => {
    if (i % 2 === 0) return escapeRe(piece);
    const name = piece.slice(2, -2).toLowerCase();
    if (seen.has(name)) return `\\k<${name}>`;
    seen.add(name);
    return `(?<${name}>[^\\n]*?)`;
  }).join("");
  return [runtime, new RegExp(source)];
}));
const bodies = tiers.TIERS.map((tier) => [tier, planning.plannerBody(tier)]);

// Splits an op content into literal text, template expansions and planner bodies.
function parts(text) {
  for (const [runtime, re] of Object.entries(templateRegex)) {
    const m = re.exec(text);
    if (!m) continue;
    const models = { fast: m.groups.fast ?? "", balanced: m.groups.balanced ?? "", deep: m.groups.deep ?? "" };
    if (expand(templates[runtime], models) !== m[0]) continue;
    return [text.slice(0, m.index), { tpl: runtime, models }, text.slice(m.index + m[0].length)].filter((p) => p !== "");
  }
  for (const [tier, body] of bodies) {
    const at = text.indexOf(body);
    if (at >= 0) return [text.slice(0, at), { body: tier }, text.slice(at + body.length)].filter((p) => p !== "");
  }
  return [text];
}

// A part list becomes an index into contents when it is one literal; every literal is stored once.
const contents = [];
const contentIndex = new Map();
const literal = (text) => {
  if (!contentIndex.has(text)) contentIndex.set(text, contents.push(text) - 1);
  return contentIndex.get(text);
};
const contentRef = (text) => {
  const ps = parts(text);
  if (ps.length === 1 && typeof ps[0] === "string") return literal(ps[0]);
  return ps.map((p) => (typeof p === "string" ? literal(p) : p));
};

const ops = [];
for (const runtime of tiers.RUNTIMES) {
  for (const tierSet of ["default", "custom"]) {
    for (const project of [undefined, PROJECT]) {
      const cfg = config.defaultConfig();
      if (tierSet === "custom") for (const r of tiers.RUNTIMES) cfg.tiers[r] = structuredClone(customTiers);
      cfg.catalog = [{ item: planning.PLANNING, ...(project ? { project } : {}), runtimes: [runtime], settings: {} }];
      for (const op of catalog.catalogOps(cfg)) {
        // The Go port installs no hook script: the hook runs `agi hook planning-guard`.
        if (op.label === "planning-guard hook script") continue;
        const { kind, path, label, item } = op;
        ops.push({
          runtime, tierSet, project: project ?? "", kind, path, label, item,
          content: contentRef(op.content ?? ""),
          markers: op.markers ?? null,
          event: op.event ?? "", matcher: op.matcher ?? "",
        });
      }
    }
  }
}

const item = catalog.catalogItem(planning.PLANNING);

console.log(JSON.stringify({
  home: HOME,
  project: PROJECT,
  constants,
  item: { id: item.id, title: item.title, description: item.description, settings: item.settings.length },
  planKinds: planning.PLAN_KINDS,
  draftStatus: planning.DRAFT_STATUS,
  reviewVerdict: planning.REVIEW_VERDICT,
  stopLines: Object.fromEntries(tiers.RUNTIMES.map((runtime) => [runtime, planning.stopLines(runtime)])),
  actionCommand: tiers.RUNTIMES.map((runtime) => ({ runtime, name: "planning", text: cont.actionCommand(runtime, "planning") })),
  actionFrontmatter: tiers.RUNTIMES.map((runtime) => ({
    runtime, text: cont.actionFrontmatter(runtime, "planning", "A <summary> & \"more\".", "[a | b] <what>"),
  })),
  codexPolicy: cont.CODEX_POLICY,
  plannerName: tiers.TIERS.map((tier) => ({ tier, text: planning.plannerName(tier) })),
  plannerBody: tiers.TIERS.map((tier) => ({ tier, text: planning.plannerBody(tier) })),
  plannerDescription: tiers.TIERS.flatMap((tier) =>
    ["", "claude-sonnet-5-5"].map((model) => ({ tier, model, text: planning.plannerDescription(tier, model) }))),
  templates,
  planningMarkdown: tiers.RUNTIMES.flatMap((runtime) => modelSets.map((models) => ({ runtime, models }))),
  contents,
  ops,
}, null, 2));
