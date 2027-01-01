//go:build race

package player

// raceOn: built with -race (slow numeric GPU cases skip; the plain run has them).
const raceOn = true
