// Synchronous module hooks (module.registerHooks) for the hook-fixture recorder,
// see run.mjs. They swap vite-plus/test for the local runner and, for imports made
// by a test file, wrap the asset modules, node:fs and node:child_process so every
// call is logged.
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const RUNNER = new URL("./vitest.mjs", import.meta.url).href;
const WRAP = "hookrec:";
const TEST_FILE = /\/tests\/[^/]+\.test\.ts$/;
const ASSET = /\/assets\/[^/]+\.mjs$/;
const EXPORT = /^export\s+(?:async\s+)?(?:function\*?|const|let|class)\s+([A-Za-z_$][\w$]*)/gm;

export function resolve(specifier, context, next) {
  if (specifier === "vite-plus/test") return { url: RUNNER, shortCircuit: true };
  if (!TEST_FILE.test(context.parentURL ?? "")) return next(specifier, context);
  if (specifier === "node:fs" || specifier === "node:child_process") {
    return { url: `${WRAP}builtin:${specifier}`, shortCircuit: true };
  }
  const resolved = next(specifier, context);
  if (ASSET.test(resolved.url)) return { url: `${WRAP}asset:${resolved.url}`, shortCircuit: true };
  return resolved;
}

export function load(url, context, next) {
  if (!url.startsWith(WRAP)) return next(url, context);
  const target = url.slice(WRAP.length);
  if (target.startsWith("builtin:")) {
    const name = target.slice("builtin:".length);
    const names = Object.keys(process.getBuiltinModule(name)).filter((n) => n !== "default");
    const source = [
      `import * as real from ${JSON.stringify(name)};`,
      `const wrapped = globalThis.__hookrec.builtin(${JSON.stringify(name)}, real);`,
      `export default wrapped;`,
      `export const { ${names.join(", ")} } = wrapped;`,
    ].join("\n");
    return { format: "module", source, shortCircuit: true };
  }
  const real = target.slice("asset:".length);
  const text = readFileSync(fileURLToPath(real), "utf8");
  const names = [...new Set([...text.matchAll(EXPORT)].map((m) => m[1]))];
  const asset = real.slice(real.lastIndexOf("/") + 1);
  const source = [
    `import * as real from ${JSON.stringify(real)};`,
    `const wrap = globalThis.__hookrec.wrap;`,
    ...names.map(
      (n) => `export const ${n} = wrap(${JSON.stringify(asset)}, ${JSON.stringify(n)}, real.${n});`,
    ),
  ].join("\n");
  return { format: "module", source, shortCircuit: true };
}
