// Regenerates continue.json from the TypeScript reference CLI (its deps must be installed):
//   node internal/items/continue/testdata/gen.mjs /path/to/agent-config > internal/items/continue/testdata/continue.json
const root = process.argv[2];
const cont = await import(`${root}/src/continue.ts`);
const kaneo = await import(`${root}/src/kaneo.ts`);
const tiers = await import(`${root}/src/tiers.ts`);

const modelSets = [
  { fast: "fast-model", balanced: "balanced-model", deep: "deep-model" },
  { fast: "claude-haiku-5-5", balanced: "claude-sonnet-5-5", deep: "gpt-5.5, high effort" },
];
const briefDirs = ["~/.local/state/agent-config/briefs", "${XDG_STATE_HOME:-~/.local/state}/agent-config/briefs"];
const frontmatter = [
  { name: "continue", summary: "Do the thing.", argumentHint: cont.ARGUMENT_HINT },
  { name: "brief", summary: "Say \"hi\" & <go>.", argumentHint: "[<EPIC-ID>]" },
];

console.log(JSON.stringify({
  constants: {
    CONTINUE: cont.CONTINUE,
    PARALLEL_WAVE: cont.PARALLEL_WAVE,
    ARGUMENT_HINT: cont.ARGUMENT_HINT,
    GH_STATE: cont.GH_STATE,
    CODEX_POLICY: cont.CODEX_POLICY,
  },
  epicPrQuery: cont.epicPrQuery(),
  actionCommand: tiers.RUNTIMES.map((runtime) => ({ runtime, name: "brief", text: cont.actionCommand(runtime, "brief") })),
  continueCommand: tiers.RUNTIMES.map((runtime) => ({ runtime, text: cont.continueCommand(runtime) })),
  kaneoEpicCloseStep: tiers.RUNTIMES.map((runtime) => {
    const scribe = cont.CALL[runtime](kaneo.SCRIBE);
    return { scribe, text: cont.kaneoEpicCloseStep(scribe) };
  }),
  actionFrontmatter: tiers.RUNTIMES.flatMap((runtime) =>
    frontmatter.map((f) => ({ runtime, ...f, text: cont.actionFrontmatter(runtime, f.name, f.summary, f.argumentHint) }))),
  continueMarkdown: tiers.RUNTIMES.flatMap((runtime) =>
    modelSets.map((models, i) => {
      const briefDir = briefDirs[i];
      return { runtime, models, briefDir, text: cont.continueMarkdown(runtime, models, briefDir) };
    })),
}));
