// Command bench-cost measures spec 030's cost collection on a real node
// (specs/030-cost-and-delivery-insights, T025; criterion 33).
//
//	bench-cost year   -db PATH [-seed N]
//	bench-cost sample -db PATH -kubeconfig PATH [-n 12]
//
// Both seed a world of 50 Deployments (5 Projects, each with one
// Application of 5 Components in a dev and a prod Environment, dev
// promoting to prod) into the store at PATH, migrating it first.
//
// year drives the real CostCollector through 13 months and 2 days of
// 5-minute marks ending now, on a fake clock: a synthetic sampler puts
// the 50 Deployments on 2 nodes, a synthetic usage reader fills used
// hours through the real CostUse, the real daily pass rolls up and
// purges, and 20 deploys a day are recorded through the real delivery
// store. It then reports the file size, the live pages and each table's
// rows. The store is what a year of collection leaves behind, so it's
// also the one to time queries against.
//
// sample runs the platform's real sampler against the cluster at
// kubeconfig and adds the 50 synthetic Deployments to it (their holders
// split over the cluster's first node and a synthetic second one). Each
// of n ticks of the real CostCollector is timed: wall time, and the
// process's CPU time (Linux), the tick being the only work in the
// process.
package main
