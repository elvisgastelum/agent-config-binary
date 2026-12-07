// Package admin is the Uninstall and Update agent-config version flows of the full-screen app,
// like uninstallFlow and selfUpdateFlow in TS src/tui.ts. Uninstall drives app.UninstallSelection;
// the update runs the selfupdate package in this process, never another one. The only child
// process is the optional re-apply with the new binary.
package admin
