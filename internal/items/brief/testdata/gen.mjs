// Regenerates brief.json from the TypeScript reference CLI (its deps must be installed):
//   node internal/items/brief/testdata/gen.mjs /path/to/agent-config > internal/items/brief/testdata/brief.json
const root = process.argv[2];
const HOME = "/fake-home";
const PROJECT = "/repo";
for (const key of Object.keys(process.env)) {
  if (/^(XDG_|CLAUDE_|CODEX_|PI_|AGENT_CONFIG_|MODEL_LADDER_)/.test(key)) delete process.env[key];
}
process.env.HOME = HOME;

const brief = await import(`${root}/src/brief.ts`);
const catalog = await import(`${root}/src/catalog.ts`);
const config = await import(`${root}/src/config.ts`);
const tiers = await import(`${root}/src/tiers.ts`);

const cfg = config.defaultConfig();
// catalog.ts modelName, which is not exported.
const modelName = (runtime, tm, effort = tm.fast.effort, tier = "fast") => {
  const { model } = tm[tier];
  if (runtime === "codex" || !model) return `${model || "session model"}, ${effort} effort`;
  return model;
};
const defaultModels = (runtime) => {
  const tm = cfg.tiers[runtime];
  return {
    fast: modelName(runtime, tm),
    balanced: modelName(runtime, tm, tm.balanced.effort, "balanced"),
    deep: modelName(runtime, tm, tm.deep.effort, "deep"),
  };
};

const briefDirs = [
  "~/.local/state/agent-config/briefs",
  "${XDG_STATE_HOME:-~/.local/state}/agent-config/briefs",
];
const markdown = tiers.RUNTIMES.flatMap((runtime) =>
  [{ fast: "fast-model", balanced: "balanced-model", deep: "deep-model" }, defaultModels(runtime)].flatMap(
    (models) =>
      briefDirs.map((briefDir) => ({
        runtime,
        models,
        briefDir,
        text: brief.briefMarkdown(runtime, models, briefDir),
      })),
  ),
);

const item = catalog.CATALOG.find((i) => i.id === "brief");
const rel = (path, base) => (path.startsWith(`${base}/`) ? path.slice(base.length + 1) : path);
const ops = ["user", "project"].flatMap((scope) => {
  const project = scope === "project" ? PROJECT : undefined;
  const base = project ?? HOME;
  return tiers.RUNTIMES.map((runtime) => ({
    scope,
    runtime,
    ops: item
      .ops({ item: "brief", project, runtimes: [runtime], settings: {} }, runtime, cfg)
      .map((op) => ({
        kind: op.kind,
        path: rel(op.path, base),
        label: op.label,
        content: op.content ?? null,
        matcher: op.matcher ?? null,
        event: op.event ?? null,
        command: op.command ?? null,
        executable: op.executable ?? false,
      })),
  }));
});

console.log(JSON.stringify({
  constants: {
    BRIEF_HINT: brief.BRIEF_HINT,
    FAST_REVIEW_APPROVAL: brief.FAST_REVIEW_APPROVAL,
    BRIEF_GUARD_MATCHER: brief.BRIEF_GUARD_MATCHER,
  },
  home: HOME,
  project: PROJECT,
  markdown,
  ops,
}, null, 2));
