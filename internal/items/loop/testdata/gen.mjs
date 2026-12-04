// Regenerates loop.json from the TypeScript reference CLI (its deps must be installed):
//   node internal/items/loop/testdata/gen.mjs /path/to/agent-config > internal/items/loop/testdata/loop.json
const root = process.argv[2];
const loop = await import(`${root}/src/loop.ts`);
const store = await import(`${root}/src/store.ts`);
const planning = await import(`${root}/src/planning.ts`);
const cont = await import(`${root}/src/continue.ts`);
const kaneo = await import(`${root}/src/kaneo.ts`);
const tiers = await import(`${root}/src/tiers.ts`);

const constants = {};
for (const [key, value] of [...Object.entries(loop), ...Object.entries(store)]) {
  if (typeof value === "string") constants[key] = value;
}
Object.assign(constants, {
  PLANS_DIR: planning.PLANS_DIR,
  PLAN_DB: planning.PLAN_DB,
  STORE_WRITE_PREFIX: planning.STORE_WRITE_PREFIX,
  PYTHON_FALLBACK: planning.PYTHON_FALLBACK,
});

const phases = ["explore", "plan", "edit", "risk", "review", "fix"];
const reviewers = ["`ladder-reviewer-deep`", "the reviewer"];
const branches = ["main", "<epic-branch>"];
const reviews = [loop.ROUTED_REVIEW, "custom review"];
const modelSets = [
  { fast: "fast-model", balanced: "balanced-model", deep: "deep-model" },
  { fast: "claude-haiku-5-5", balanced: "claude-sonnet-5-5", deep: "gpt-5.5, high effort" },
];

const storeAccess = [{ scribe: "the scribe", runtime: null, text: store.storeAccess("the scribe") }];
for (const runtime of tiers.RUNTIMES) {
  const scribe = cont.CALL[runtime](kaneo.SCRIBE);
  storeAccess.push({ scribe, runtime, text: store.storeAccess(scribe) });
}

console.log(JSON.stringify({
  constants,
  storeMigration: planning.STORE_MIGRATION,
  phase: Object.fromEntries(phases.map((name) => [name, loop.phase(name)])),
  storePrLine: loop.storePrLine(),
  storeGlob: store.storeGlob(),
  setStatus: store.setStatus("in-progress"),
  setEpicMerged: store.setEpicMerged(),
  prDelivery: loop.prDelivery(),
  epicClosingStep: reviewers.map((reviewer) => ({ reviewer, text: loop.epicClosingStep(reviewer) })),
  ticketPhases: branches.flatMap((branch) =>
    reviews.map((review) => ({ branch, review, phases: loop.ticketPhases(branch, review) }))),
  modelRouting: tiers.RUNTIMES.flatMap((runtime) =>
    modelSets.flatMap((models) =>
      reviews.map((review) => ({ runtime, models, review, text: loop.modelRouting(runtime, models, review) })))),
  storeAccess,
}, null, 2));
