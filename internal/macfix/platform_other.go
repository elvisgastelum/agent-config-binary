//go:build !darwin

package macfix

// Supported reports whether diagnose and fix can run here: they repair macOS only, so every
// other system gets UnsupportedMessage instead.
const Supported = false
