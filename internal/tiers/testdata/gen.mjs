// Regenerates tiers.json from the TypeScript reference CLI:
//   node internal/tiers/testdata/gen.mjs /path/to/agent-config > internal/tiers/testdata/tiers.json
const root = process.argv[2];
const t = await import(`${root}/src/tiers.ts`);
const agentNames = {};
for (const role of t.ROLES) for (const tier of t.TIERS) agentNames[`${role}/${tier}`] = t.agentName(role, tier);
const defaultTierMaps = Object.fromEntries(t.RUNTIMES.map((r) => [r, t.defaultTierMap(r)]));
console.log(JSON.stringify({
  runtimes: t.RUNTIMES, tiers: t.TIERS, roles: t.ROLES, efforts: t.EFFORTS, reviewLenses: t.REVIEW_LENSES,
  orchestrator: t.ORCHESTRATOR, runtimeLabels: t.RUNTIME_LABELS, tierLabels: t.TIER_LABELS,
  defaultTierMaps, defaultReviewTiers: t.DEFAULT_REVIEW_TIERS, agentNames,
}, null, 2));
