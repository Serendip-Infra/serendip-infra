// Package topology decides what shape a cluster's machines should take
// (specs/031-small-3-more-nodes, plan decision 11): whether a machine can
// join, in which role, and the ordered plans that change how many
// control-plane members there are. It is pure: no I/O, no clock, no
// store. It recommends, plans and refuses; it never applies anything.
//
// The rule it holds to: the control plane has an odd number of members.
// Two members survive no more failures than one, and add a second
// machine whose loss stops the cluster, so two (or four) is never an end
// state; it is only ever passed through, for minutes, inside a plan.
//
// Its numbers come from the machines' own reports, and what the cluster's
// components need (such as a kernel minimum) is passed in by the profile,
// so the package names no product.
package topology
