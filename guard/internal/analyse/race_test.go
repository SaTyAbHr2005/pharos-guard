//go:build race

package analyse

// slower is how much longer the time checks may take. The race detector makes
// everything about ten times slower.
const slower = 10
