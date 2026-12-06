// Package cost prices what Serendip measures (specs/030-cost-and-delivery-
// insights, plan decisions 2, 11 and 11a). It is pure: no I/O, no clock,
// no store. Callers pass in expenses, settings and measured quantities and
// get amounts back.
//
// Three layers are never mixed (spec "The model"):
//
//   - resource units, measured: Quantities, integrated over time into
//     millicore-seconds and byte-seconds;
//   - expenses, entered by an Owner: Expense, one of four kinds (asset,
//     one-off, recurring, bill), where the kind decides the class (CAPEX or
//     OPEX) and how the amount spreads over time;
//   - money, derived at query time: Micro, integer millionths of the
//     platform's currency, never stored. Floats appear only when rendering.
//
// Every date on an expense is a UTC day and every month a UTC month, so a
// price is constant within a UTC day and pricing a day equals summing its
// hours. An amount spread over N hours is split so its hours add up to it
// exactly, in millionths (see spreadHour): a 30-a-month subscription is 30
// over the month, not 29.999568.
package cost
