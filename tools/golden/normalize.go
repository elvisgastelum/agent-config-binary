package main

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/elvisgastelum/agent-config/internal/golden"
)

// Rule documents one normalisation token.
type Rule = golden.Rule

// Normalizer rewrites recorded text into environment-independent form.
type Normalizer = golden.Normalizer

// Rules lists every token the normaliser can emit.
func Rules() []Rule { return golden.Rules() }

// NewNormalizer builds a normaliser for one sandbox root.
func NewNormalizer(root, tsDir, nodeBin, tsVersion, nodeVersion string) *Normalizer {
	return golden.NewNormalizer(root, tsDir, nodeBin, tsVersion, nodeVersion)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
