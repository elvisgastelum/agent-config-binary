// Records manifest-0.26.saved.json and keys.json from the TypeScript 0.26.0 CLI (edadfb8):
//   HOME=$T XDG_STATE_HOME=$T/state bun oracle.ts manifest-0.26.json .   (run from the TS checkout)
import { mkdirSync, copyFileSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
const [, , fixture, out] = process.argv;
const state = process.env.XDG_STATE_HOME!;
mkdirSync(join(state, "agent-config"), { recursive: true });
copyFileSync(fixture, join(state, "agent-config", "manifest.json"));
const ops = await import("/home/dev/Projects/agent-config/src/ops.ts");
const m = ops.loadManifest();
ops.saveManifest(m);
writeFileSync(out + "/manifest-0.26.saved.json", readFileSync(join(state, "agent-config", "manifest.json"), "utf8"));
const keys = m.records.map((r: any) => ops.recordKey(r));
const opList = [
  { kind: "file", runtime: "claude", component: "agents", path: "/a/f.md", label: "f", content: "x" },
  { kind: "block", runtime: "claude", component: "memory", path: "/a/CLAUDE.md", label: "b", content: "x" },
  { kind: "block", runtime: "claude", component: "catalog", path: "/a/CLAUDE.md", label: "b", content: "x", markers: [["<!-- B -->", "<!-- E -->"]] },
  { kind: "block", runtime: "claude", component: "catalog", path: "/a/CLAUDE.md", label: "b", content: "x", markers: [] },
  { kind: "json-set", runtime: "claude", component: "settings", path: "/a/s.json", label: "j", pointer: ["a", "b/c", "d"], value: 1 },
  { kind: "json-set", runtime: "claude", component: "settings", path: "/a/s.json", label: "j", pointer: [], value: 1 },
  { kind: "json-hook", runtime: "claude", component: "hooks", path: "/a/s.json", label: "h", event: "Stop", matcher: "", command: "agi hook x" },
  { kind: "frontmatter", runtime: "claude", component: "agents", path: "/a/x.md", label: "m", key: "model", value: "haiku" },
  { kind: "frontmatter", runtime: "claude", component: "agents", path: "/a/x.md", label: "m", key: "", value: "haiku" },
];
writeFileSync(out + "/keys.json", JSON.stringify({ recordKeys: keys, ops: opList, opKeys: opList.map((o: any) => ops.opKey(o)) }, null, 2) + "\n");
