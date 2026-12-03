// Package migrate ports src/migrate.ts of the TypeScript 0.26.0 CLI: the one-time move from
// the pre-rename layout (model-ladder) to agent-config. It never overwrites anything already
// in the new location and never stops a command: problems come back as warnings.
//
// Intentional differences from the TypeScript CLI:
//   - Error text inside warnings is Go's (for example "rename a b: permission denied"), not
//     Node's ("EACCES: permission denied, rename 'a' -> 'b'").
//   - A manifest whose top level is an array or a string is treated as an empty object; the
//     TypeScript CLI would spread it into index keys.
//   - A manifest record that is a string or an array makes a merge or a manifest rewrite fail;
//     the TypeScript CLI would spread it into index keys. A null record fails in both, as it does
//     there, and a number or boolean record spreads to an empty object.
//   - A number too large for a float64 (such as 1e400) is written as null, as JSON.stringify
//     does, but it no longer matches a "Infinity" string when records are paired by target.
package migrate
