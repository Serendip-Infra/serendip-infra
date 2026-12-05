// Package delivery classifies deploys and computes DORA-aligned delivery
// insights from delivery records (specs/030-cost-and-delivery-insights,
// spec items 8-10, plan decisions 13 and 17). It is pure: no I/O, no
// clock, no store. The reconciler passes in what a pass saw and gets the
// advanced record back; the API passes in the records and Incidents the
// reader may read and gets the metrics, their evidence and the limitations.
//
// The two failure measures are never presented as the same thing:
//
//   - the rollout failure rate (platform-observed, not a DORA metric):
//     counted deploys the platform reported failed at any point (including
//     ones that recovered by themselves), or that timed out and never
//     became Ready; a deploy only late to Ready is lateReady, not a
//     failure (criterion 26);
//   - the change fail rate (DORA-aligned): counted deploys that needed a
//     person to act, a rollback after Ready or a new deploy ending a
//     failure.
//
// Both divide by the settled counted deploys. A deploy superseded with no
// earlier failure never ran long enough to judge and is left out of both
// sides of both rates, as is an unresolved failure until it settles.
package delivery
