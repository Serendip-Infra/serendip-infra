// Package longhorn is the replicated storage package (spec 032 plan
// decision 14): optional, off by default, and offered only with three or
// more nodes. It keeps two copies of each volume on different nodes, so an
// app can start again on another one. Installed with Helm (ADR 0010), with
// the settings its trial ran with (profiles/small-3/bench/longhorn).
package longhorn
