// Regenerates t3.json from the TypeScript reference CLI (its deps must be installed):
//   node internal/items/t3/testdata/gen.mjs /path/to/agent-config > internal/items/t3/testdata/t3.json
const root = process.argv[2];
const HOME = "/fake-home";
const PROJECT = "/repo";
for (const key of Object.keys(process.env)) {
  if (/^(XDG_|CLAUDE_|CODEX_|PI_|AGENT_CONFIG_|MODEL_LADDER_)/.test(key)) delete process.env[key];
}
process.env.HOME = HOME;

// catalog.ts first: t3.ts, brief.ts and catalog.ts import each other, and this order resolves it.
const catalog = await import(`${root}/src/catalog.ts`);
const t3 = await import(`${root}/src/t3.ts`);
const config = await import(`${root}/src/config.ts`);
const tiers = await import(`${root}/src/tiers.ts`);

const cfg = config.defaultConfig();
const defaultModels = (runtime) => {
  const tm = cfg.tiers[runtime];
  return { fast: tm.fast.model, balanced: tm.balanced.model, deep: tm.deep.model };
};
const modelSets = (runtime) => [
  { fast: "fast-model", balanced: "balanced-model", deep: "deep-model" },
  defaultModels(runtime),
];

const blocks = [
  ...tiers.RUNTIMES.map((r) => [r]),
  ["codex", "opencode", "pi"],
  ["opencode", "codex"],
].map((runtimes) => ({ runtimes, text: t3.t3InstructionsBlock(runtimes) }));

const perRuntime = tiers.RUNTIMES.map((runtime) => ({
  runtime,
  question: t3.questionRule(runtime),
  questionTool: t3.QUESTION_TOOLS[runtime] ?? null,
  brief: t3.t3BriefSection(runtime),
  planning: t3.t3PlanningSection(runtime),
  withModels: modelSets(runtime).map((models) => ({
    models,
    skill: t3.t3SkillMarkdown(runtime, models),
    continue: t3.t3ContinueSection(runtime, models),
  })),
}));

const item = catalog.CATALOG.find((i) => i.id === t3.T3_ITEM);
const rel = (path, base) => (path.startsWith(`${base}/`) ? path.slice(base.length + 1) : path);
const opsFor = (project, runtimes, runtime) =>
  item.ops({ item: t3.T3_ITEM, project, runtimes, settings: {} }, runtime, cfg).map((op) => ({
    kind: op.kind,
    path: rel(op.path, project ?? HOME),
    label: op.label,
    content: op.content,
    markers: op.markers ?? null,
  }));
const ops = [
  ...["user", "project"].flatMap((scope) =>
    tiers.RUNTIMES.map((runtime) => {
      const project = scope === "project" ? PROJECT : undefined;
      return { scope, runtimes: [runtime], runtime, ops: opsFor(project, [runtime], runtime) };
    }),
  ),
  ...tiers.RUNTIMES.map((runtime) => ({
    scope: "project",
    runtimes: [...tiers.RUNTIMES],
    runtime,
    ops: opsFor(PROJECT, [...tiers.RUNTIMES], runtime),
  })),
];

console.log(JSON.stringify({
  constants: {
    T3_ITEM: t3.T3_ITEM,
    T3_SKILL: t3.T3_SKILL,
    T3_SERVER: t3.T3_SERVER,
    T3_GATE: t3.T3_GATE,
    T3_SECTION_HEADING: t3.T3_SECTION_HEADING,
    VISUAL_RULE: t3.VISUAL_RULE,
    T3_DELEGATE_TOOL: t3.T3_DELEGATE_TOOL,
  },
  title: item.title,
  description: item.description,
  composed: catalog.T3_COMPOSED_ITEMS,
  home: HOME,
  project: PROJECT,
  blocks,
  kaneo: t3.t3KaneoSection(),
  perRuntime,
  ops,
}, null, 2));
