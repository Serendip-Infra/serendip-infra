// Command bench-activity measures the activity log at a million entries
// (specs/035-hardening-and-console-gaps, T021; criterion 6).
//
//	bench-activity fill    -db PATH [-rows N] [-seed N]
//	bench-activity upgrade -db PATH
//	bench-activity write   -db PATH [-n N] [-raw]
//	bench-activity pages   -db PATH [-n N]
//
// fill makes a store and writes N audit rows over a year into it, in the
// proportions and sizes of the dev store's own (2026-12-27: 33,505 rows, nine
// in ten Serendip's). It writes them as before migration 0024, so it runs in
// a build from before that; upgrade then migrates a copy and fills the older
// rows in, as serendipd does after a start.
//
// write times status writes through the resource store, one after another. The
// same command in a build from before 0024, on the store that wasn't
// upgraded, is what it's compared with: main.go and fill.go build there
// without pages.go. A disk's speed drifts by more than the difference, so
// alternate many short runs and pool their times
// (specs/035-hardening-and-console-gaps/testdata/t021-writes.sh).
//
// pages times the first page of every filter over HTTP, authorization
// included, and status writes meanwhile.
//
// Never give it a live serendipd's store.
package main
