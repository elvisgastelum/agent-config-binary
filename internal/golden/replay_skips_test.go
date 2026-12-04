package golden

// replaySkips lists the recorded scenarios that cannot replay against the real agi yet. Each
// entry is one "<group>/<scenario>" key with a reason such as "CLI command not ported: install".
//
// The list must shrink as the remaining commands and flag refusals are ported. It is enforced both
// ways by TestReplayRealAgi: a listed scenario that now replays with no unlisted difference
// fails as a stale skip, and an unlisted scenario that fails is a failure.
var replaySkips = map[string]string{}
