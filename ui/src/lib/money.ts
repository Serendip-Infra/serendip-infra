/** An amount with its currency: two decimals, or three significant digits below a cent. */
export function money(v: number, currency?: string): string {
  const n = v !== 0 && Math.abs(v) < 0.01 ? v.toPrecision(3) : v.toFixed(2);
  return currency ? `${n} ${currency}` : n;
}
