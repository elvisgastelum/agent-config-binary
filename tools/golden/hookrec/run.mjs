// Hook-fixture recorder: runs one TS hook test file of the pinned agent-config
// checkout and logs, as JSON lines, every call the test makes into an assets/*.mjs
// module and every hook script it spawns. Each decide() call whose arguments are
// plain JSON is also replayed as a real hook run (stdin JSON in, stdout out), so
// the fixture holds both what the test asserted on and what the hook prints.
//
// Usage: node run.mjs <test file> <out.jsonl>
// Environment: HOOKREC_SANDBOX is the sandbox root (HOME and TMPDIR live in it);
// the working directory is the sandbox project. Driven by tools/golden hooks.
import * as realChild from "node:child_process";
import * as realFs from "node:fs";
import { registerHooks } from "node:module";
import { load, resolve } from "./hooks.mjs";
import { basename, join, relative } from "node:path";
import { pathToFileURL } from "node:url";

const [testFile, outFile] = process.argv.slice(2);
const sandbox = process.env.HOOKREC_SANDBOX;
if (!testFile || !outFile || !sandbox) {
  process.stderr.write("usage: HOOKREC_SANDBOX=DIR node run.mjs <test file> <out.jsonl>\n");
  process.exit(2);
}
const testName = basename(testFile);
const testLines = realFs.readFileSync(testFile, "utf8").split("\n");
const HIDDEN_ENV = new Set(["PATH", "HOOKREC_SANDBOX"]);

let current = "";
let seq = 0;
let tempCount = 0;

/** process.env or a given env, without PATH and the recorder's own variables. */
function envOf(env) {
  return Object.fromEntries(
    Object.entries(env ?? {})
      .filter(([k, v]) => !HIDDEN_ENV.has(k) && v !== undefined)
      .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)),
  );
}

/** JSON-safe form of a value; non-JSON values become tagged objects. */
function serialize(value) {
  if (value === undefined) return { $undefined: true };
  if (typeof value === "function") return { $function: value.name || "anonymous" };
  if (typeof value === "bigint") return { $bigint: String(value) };
  if (typeof value === "number" && !Number.isFinite(value)) return { $number: String(value) };
  if (value instanceof RegExp) return { $regexp: String(value) };
  if (value instanceof Set) return { $set: [...value].map(serialize) };
  if (value instanceof Map) return { $map: [...value].map(([k, v]) => [serialize(k), serialize(v)]) };
  if (value instanceof Error) return { $error: value.message };
  if (Array.isArray(value)) return value.map(serialize);
  if (value && typeof value === "object") {
    return Object.fromEntries(Object.entries(value).map(([k, v]) => [k, serialize(v)]));
  }
  return value;
}

/** True when JSON.stringify keeps the value whole (no functions, sets, maps...). */
function plainJSON(value) {
  if (value === null || ["string", "number", "boolean", "undefined"].includes(typeof value)) {
    return typeof value !== "number" || Number.isFinite(value);
  }
  if (Array.isArray(value)) return value.every((v) => v !== undefined && plainJSON(v));
  if (typeof value === "object" && Object.getPrototypeOf(value) === Object.prototype) {
    return Object.values(value).every(plainJSON);
  }
  return false;
}

/**
 * The test file line that made the current call: the outermost frame in the test
 * file, which is the assertion even when a helper made the call, and the
 * statement around it. via lists the inner test-file lines (helpers) when any.
 */
function callSite() {
  const stack = new Error().stack ?? "";
  const escaped = testName.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const lines = [...stack.matchAll(new RegExp(`${escaped}:(\\d+):\\d+`, "g"))].map((m) => Number(m[1]));
  if (lines.length === 0) return { src: `tests/${testName}`, assert: "" };
  const line = lines[lines.length - 1];
  const via = lines.slice(0, -1).map((l) => `tests/${testName}:${l}`);
  let start = line;
  for (let i = line - 1; i >= Math.max(1, line - 6); i--) {
    const text = testLines[i - 1].trim();
    if (text.endsWith(";") || text.endsWith("{") || text.endsWith("}")) break;
    if (text.includes("expect(")) {
      start = i;
      break;
    }
  }
  let end = line;
  for (let i = line; i <= Math.min(testLines.length, line + 15); i++) {
    end = i;
    if (testLines[i - 1].trim().endsWith(";")) break;
  }
  const assert = testLines
    .slice(start - 1, end)
    .map((l) => l.trim())
    .join("\n");
  return { src: `tests/${testName}:${line}`, ...(via.length > 0 ? { via } : {}), assert };
}

const MAX_FILE = 1 << 20;

/** Every directory, file, symlink and git repository under the sandbox root, bin/ aside. */
function snapshot() {
  const entries = [];
  const walk = (dir) => {
    for (const name of realFs.readdirSync(dir).sort()) {
      const path = join(dir, name);
      if (dir === sandbox && name === "bin") continue;
      const rel = relative(sandbox, path);
      const st = realFs.lstatSync(path);
      if (st.isSymbolicLink()) {
        entries.push({ path: rel, link: realFs.readlinkSync(path) });
      } else if (st.isDirectory()) {
        if (name === ".git") continue;
        const head = join(path, ".git", "HEAD");
        if (realFs.existsSync(head)) {
          const ref = realFs.readFileSync(head, "utf8").trim();
          entries.push({ path: rel, git: ref.replace(/^ref: refs\/heads\//, "") });
        } else {
          entries.push({ path: rel, dir: true });
        }
        walk(path);
      } else if (st.isFile()) {
        if (st.size > MAX_FILE) throw new Error(`hookrec: ${rel} is over 1 MiB; refusing to snapshot it`);
        const entry = { path: rel, content: realFs.readFileSync(path).toString("base64") };
        if (st.mode & 0o111) entry.exec = true;
        entries.push(entry);
      }
    }
  };
  walk(sandbox);
  return entries;
}

let runner;

/** The running test's name; calls made while collecting name their describe, or the module. */
function testOf() {
  if (current !== "") return current;
  const path = runner?.collecting() ?? "";
  return path === "" ? "(module)" : `(collecting) ${path}`;
}

function emit(record) {
  realFs.appendFileSync(outFile, `${JSON.stringify({ seq: ++seq, test: testOf(), ...record })}\n`);
}

/** Runs a hook script with stdin and env as a hook host would; PATH is the recorder's. */
function hookRun(script, stdin, env, cwd) {
  const res = realChild.spawnSync(process.execPath, [script], {
    input: stdin,
    env: { ...env, PATH: process.env.PATH },
    cwd,
    encoding: "utf8",
  });
  return {
    stdin,
    env: envOf(env),
    cwd,
    stdout: res.stdout ?? "",
    stderr: res.stderr ?? "",
    exit_code: res.status ?? -1,
  };
}

const assetPaths = new Map();

function wrap(asset, name, value) {
  if (typeof value !== "function" || /^[A-Z]/.test(name)) return value;
  return function recorded(...args) {
    const site = callSite();
    const base = {
      kind: "call",
      asset,
      func: name,
      args: serialize(args),
      cwd: process.cwd(),
      env: envOf(process.env),
      ...site,
      tree: snapshot(),
    };
    let result;
    try {
      result = value.apply(this, args);
    } catch (err) {
      emit({ ...base, throws: String(err?.message ?? err) });
      throw err;
    }
    const record = { ...base, result: serialize(result) };
    if (name === "decide" && plainJSON(args[0]) && args[0] && typeof args[0] === "object") {
      // read-guard takes the env as its second argument; the others read process.env.
      const envArg = args.length > 1 ? args[1] : undefined;
      if (args.length === 1 || (asset === "read-guard.mjs" && plainJSON(envArg))) {
        const env = args.length > 1 ? envArg : process.env;
        record.hook = hookRun(assetPaths.get(asset), JSON.stringify(args[0]), env, process.cwd());
      }
    }
    emit(record);
    return result;
  };
}

/** True when a spawn runs a hook script rather than the CLI or another tool. */
function hookSpawn(file, args) {
  if (file !== "node" && file !== process.execPath) return false;
  return (args ?? []).some((a) => typeof a === "string" && a.endsWith(".mjs") && !a.endsWith("/dist/cli.mjs"));
}

function recordSpawn(file, args, opts) {
  const site = callSite();
  const options = opts ?? {};
  const env = options.env ?? process.env;
  const cwd = options.cwd ?? process.cwd();
  // Snapshot before the run, as calls are, so a hook that wrote files could not leak its writes.
  const tree = snapshot();
  const res = realChild.spawnSync(process.execPath, args, {
    input: options.input,
    env: { ...env, PATH: process.env.PATH },
    cwd,
    encoding: "utf8",
  });
  emit({
    kind: "spawn",
    argv: ["node", ...args],
    env_given: options.env !== undefined,
    ...site,
    tree,
    hook: {
      stdin: typeof options.input === "string" ? options.input : "",
      env: envOf(env),
      cwd,
      stdout: res.stdout ?? "",
      stderr: res.stderr ?? "",
      exit_code: res.status ?? -1,
    },
  });
}

function builtin(name, real) {
  const out = { ...real };
  if (name === "node:fs") {
    out.mkdtempSync = (prefix, options) => {
      const path = `${prefix}${String(++tempCount).padStart(6, "0")}`;
      real.mkdirSync(path, { mode: 0o700 });
      return typeof options === "object" && options?.encoding === "buffer" ? Buffer.from(path) : path;
    };
  } else if (name === "node:child_process") {
    for (const fn of ["execFileSync", "spawnSync"]) {
      out[fn] = (file, args, opts) => {
        if (hookSpawn(file, args)) recordSpawn(file, args, opts);
        return real[fn](file, args, opts);
      };
    }
  }
  return out;
}

globalThis.__hookrec = { wrap, builtin };
registerHooks({ resolve, load });

const assetsDir = join(testFile, "..", "..", "assets");
for (const file of realFs.readdirSync(assetsDir)) {
  if (file.endsWith(".mjs")) assetPaths.set(file, join(assetsDir, file));
}
realFs.writeFileSync(outFile, "");
runner = await import("./vitest.mjs");
await import(pathToFileURL(testFile).href);
const failed = await runner.run((name) => {
  current = name;
});
if (failed.length > 0) {
  process.stderr.write(`${failed.length} test(s) failed:\n${failed.join("\n\n")}\n`);
  process.exit(1);
}
