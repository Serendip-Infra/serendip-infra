//go:build race

package api

// raceOn is true in a -race build, where timing tests try once (spec 029
// T020): the detector slows them so much that noise no longer matters.
const raceOn = true
