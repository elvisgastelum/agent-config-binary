package golden

// replaySkips lists the recorded scenarios that cannot replay against the real agi yet. Each
// entry is one "<group>/<scenario>" key with a reason such as "CLI command not ported: install".
//
// The list must shrink as the remaining commands and flag refusals are ported. It is enforced both
// ways by TestReplayRealAgi: a listed scenario that now replays with no unlisted difference
// fails as a stale skip, and an unlisted scenario that fails is a failure.
var replaySkips = map[string]string{
	"cli/bad-flags": "status does not refuse the delegate-only --tier flag with the TS message yet, and delegate is not ported",
}
