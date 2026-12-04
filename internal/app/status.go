package app

import (
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
)

// StatusEntry is one installed record and how it compares with what is on disk.
type StatusEntry struct {
	Record *manifest.Record
	State  ops.RecordState
}

// Status is every manifest record with its state.
func (a *App) Status() ([]StatusEntry, error) {
	m, err := manifest.Load(a.Paths().StatePaths().Manifest)
	if err != nil {
		return nil, err
	}
	out := make([]StatusEntry, 0, len(m.Records))
	for _, r := range m.Records {
		state, err := a.Engine.RecordState(r)
		if err != nil {
			return nil, err
		}
		out = append(out, StatusEntry{Record: r, State: state})
	}
	return out, nil
}
