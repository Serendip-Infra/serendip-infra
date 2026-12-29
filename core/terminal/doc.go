// Package terminal keeps the terminal sessions people open in running
// instances of a Deployment (spec 035 plan decisions 14 and 15): who may have
// one, for how long, what ends it, and the two entries it leaves.
//
// A session changes no resource's desired state, only a container's own
// files, as the app itself could (the spec's reading of constitution rule 3).
// What's typed and shown passes through memory and is never written anywhere:
// nothing in this package may log it or put it in an error.
package terminal
