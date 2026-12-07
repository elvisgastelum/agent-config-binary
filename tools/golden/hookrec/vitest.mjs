// A minimal stand-in for vite-plus/test, enough for the five TS hook test files.
// Tests are collected at import time and run in order by run() in run.mjs.
import { isDeepStrictEqual, inspect } from "node:util";

const root = { name: "", items: [], before: [], after: [] };
let scope = root;
const describing = [];

/** The describe path being collected, for calls made outside any test body. */
export const collecting = () => describing.join(" > ");

export function describe(name, body) {
  const node = { name, items: [], before: [], after: [] };
  scope.items.push(node);
  const parent = scope;
  scope = node;
  describing.push(name);
  try {
    body();
  } finally {
    scope = parent;
    describing.pop();
  }
}

export function test(name, body) {
  scope.items.push({ name, body });
}
test.each = (rows) => (name, body) => {
  for (const row of rows) {
    const args = Array.isArray(row) ? row : [row];
    let i = 0;
    test(
      name.replace(/%[sdj]/g, () => String(args[i++])),
      () => body(...args),
    );
  }
};
export const it = test;
export const beforeAll = (fn) => scope.before.push(fn);
export const afterAll = (fn) => scope.after.push(fn);

/** Drops undefined object properties, as vitest's toEqual ignores them. */
function strip(value) {
  if (Array.isArray(value)) return value.map(strip);
  if (value && typeof value === "object" && Object.getPrototypeOf(value) === Object.prototype) {
    return Object.fromEntries(
      Object.entries(value)
        .filter(([, v]) => v !== undefined)
        .map(([k, v]) => [k, strip(v)]),
    );
  }
  return value;
}

function matches(actual, expected) {
  if (expected instanceof RegExp) return expected.test(String(actual));
  return String(actual).includes(String(expected));
}

function check(pass, negate, what) {
  if (pass === negate) throw new Error(`expect: ${negate ? "not " : ""}${what}`);
}

function matchers(actual, negate) {
  const show = (v) => inspect(v, { depth: 6 });
  return {
    toBe: (e) => check(Object.is(actual, e), negate, `${show(actual)} toBe ${show(e)}`),
    toEqual: (e) =>
      check(isDeepStrictEqual(strip(actual), strip(e)), negate, `${show(actual)} toEqual ${show(e)}`),
    toContain: (e) =>
      check(
        typeof actual === "string" ? actual.includes(e) : [...(actual ?? [])].includes(e),
        negate,
        `${show(actual)} toContain ${show(e)}`,
      ),
    toBeUndefined: () => check(actual === undefined, negate, `${show(actual)} toBeUndefined`),
    toBeDefined: () => check(actual !== undefined, negate, `${show(actual)} toBeDefined`),
    toBeGreaterThan: (e) => check(actual > e, negate, `${show(actual)} toBeGreaterThan ${e}`),
    toHaveLength: (e) => check(actual?.length === e, negate, `${show(actual)} toHaveLength ${e}`),
    toMatch: (e) => check(matches(actual, e), negate, `${show(actual)} toMatch ${show(e)}`),
    toThrow: (e) => {
      let error;
      try {
        actual();
      } catch (err) {
        error = err;
      }
      const pass = error !== undefined && (e === undefined || matches(error?.message, e));
      check(pass, negate, `function toThrow ${show(e)} (threw ${show(error?.message)})`);
    },
  };
}

export function expect(actual) {
  return { ...matchers(actual, false), not: matchers(actual, true) };
}

/** Runs every collected test in order, hooks scoped to their describe; returns the failures. */
export async function run(onTest) {
  const failed = [];
  const walk = async (node, names) => {
    for (const fn of node.before) await fn();
    for (const item of node.items) {
      const path = [...names, item.name];
      if (item.items) {
        await walk(item, path);
        continue;
      }
      onTest(path.join(" > "));
      try {
        await item.body();
      } catch (err) {
        failed.push(`${path.join(" > ")}: ${err?.stack ?? err}`);
      }
      onTest("");
    }
    for (const fn of node.after) await fn();
  };
  await walk(root, []);
  return failed;
}
