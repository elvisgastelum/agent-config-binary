package main

func handoffFlows() []Flow {
	g := groupHandoff
	var out []Flow
	url := "--url " + kaneoURL

	// r. Every item at user scope with every runtime it supports. Only the last install and
	// the re-apply record a tree; the manifest grows with every step.
	r := newFlow(g, "handoff-user-full").rt(allRuntimes...)
	r.install("model-ladder", "").install("kaneo", url)
	for _, item := range []string{"commit", "continue", "brief", "planning", "t3-code-integration", "figma-source-of-truth"} {
		r.install(item, "")
	}
	r.rt("claude").install("statusline", "").install("bypass-permissions", "").quiet()
	r.rt(allRuntimes...).install("fix-claude-code-permissions", "").
		reapply("model-ladder", "").statusJSON().catalogJSON()
	out = append(out, r.build())

	// s. The ladder at user scope, then every project-capable item in the repository.
	s := newFlow(g, "handoff-project-full").rt(allRuntimes...)
	s.install("model-ladder", "").project().install("kaneo", url)
	for _, item := range []string{"commit", "continue", "brief", "planning"} {
		s.install(item, "")
	}
	s.install("t3-code-integration", "").quiet().install("figma-source-of-truth", "").
		reapply("commit", "").statusJSON().catalogJSON()
	out = append(out, s.build())

	return out
}
