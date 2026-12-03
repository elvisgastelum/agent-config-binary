// Regenerates paths.json from the TypeScript reference CLI:
//   node internal/paths/testdata/gen.mjs /path/to/agent-config > internal/paths/testdata/paths.json
// Each case runs the TS path functions under exactly the listed environment variables.
const root = process.argv[2];
const p = await import(`${root}/src/paths.ts`);
const t = await import(`${root}/src/tiers.ts`);
const VARS = ["HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "PI_CODING_AGENT_DIR"];
const cases = [
  { name: "home only", env: { HOME: "/home/u" } },
  { name: "xdg config", env: { HOME: "/home/u", XDG_CONFIG_HOME: "/x/config" } },
  { name: "xdg state", env: { HOME: "/home/u", XDG_STATE_HOME: "/x/state" } },
  { name: "xdg both", env: { HOME: "/home/u", XDG_CONFIG_HOME: "/x/config", XDG_STATE_HOME: "/x/state" } },
  { name: "empty xdg falls back", env: { HOME: "/home/u", XDG_CONFIG_HOME: "", XDG_STATE_HOME: "" } },
  { name: "claude override", env: { HOME: "/home/u", CLAUDE_CONFIG_DIR: "/c/claude" } },
  { name: "codex override", env: { HOME: "/home/u", CODEX_HOME: "/c/codex" } },
  { name: "pi override", env: { HOME: "/home/u", PI_CODING_AGENT_DIR: "/c/pi" } },
  { name: "empty overrides fall back", env: { HOME: "/home/u", CLAUDE_CONFIG_DIR: "", CODEX_HOME: "", PI_CODING_AGENT_DIR: "" } },
  { name: "all overrides", env: { HOME: "/home/u", XDG_CONFIG_HOME: "/x/config", XDG_STATE_HOME: "/x/state", CLAUDE_CONFIG_DIR: "/c/claude", CODEX_HOME: "/c/codex", PI_CODING_AGENT_DIR: "/c/pi" } },
  { name: "trailing slashes", env: { HOME: "/home/u/", XDG_CONFIG_HOME: "/x/config/", XDG_STATE_HOME: "/x/state/", CLAUDE_CONFIG_DIR: "/c/claude/" } },
  { name: "relative values", env: { HOME: "rel/home", XDG_CONFIG_HOME: "rel/config", CODEX_HOME: "./codex" } },
];
const out = cases.map(({ name, env }) => {
  for (const v of VARS) delete process.env[v];
  Object.assign(process.env, env);
  return {
    name, env,
    want: {
      home: p.home(), statePaths: p.statePaths(), briefsDir: p.briefsDir(), configPath: p.configPath(),
      claudeDir: p.claudeDir(), claudeJsonPath: p.claudeJsonPath(), opencodeDir: p.opencodeDir(),
      codexDir: p.codexDir(), piDir: p.piDir(), legacyDirs: p.legacyDirs(),
      runtimeDir: Object.fromEntries(t.RUNTIMES.map((r) => [r, p.runtimeDir(r)])),
    },
  };
});
console.log(JSON.stringify({ legacyName: p.LEGACY_NAME, runtimeBin: p.RUNTIME_BIN, cases: out }, null, 2));
