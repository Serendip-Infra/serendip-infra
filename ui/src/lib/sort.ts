/** What a column is sorted by. A time starts newest first, anything else from A or the least, as Azure's lists do. */
export interface SortColumn<T> {
  by: (item: T) => string | number;
  time?: true;
}

/** Columns by their heading; a heading that isn't here can't be sorted by. */
export type SortColumns<T> = Record<string, SortColumn<T>>;

export interface Sorting {
  heading: string;
  desc: boolean;
}

const slug = (heading: string) => heading.toLowerCase().replace(/[^a-z]+/g, "-");

/** The order in an address (?sort=started, or -started for the other way round); usual when it names no column. */
export function sortingOf<T>(param: string | null, columns: SortColumns<T>, usual: Sorting): Sorting {
  const desc = param?.startsWith("-") ?? false;
  const heading = Object.keys(columns).find((h) => slug(h) === (desc ? param!.slice(1) : param));
  return heading === undefined ? usual : { heading, desc };
}

/** What choosing a heading leads to, for the address: the other way round when it's sorted by it already. */
export function nextSort<T>(heading: string, now: Sorting, columns: SortColumns<T>): string {
  const desc = now.heading === heading ? !now.desc : columns[heading]?.time === true;
  return (desc ? "-" : "") + slug(heading);
}

/** items in that order. Equal ones keep the order they came in. */
export function sorted<T>(items: T[], { heading, desc }: Sorting, columns: SortColumns<T>): T[] {
  const by = columns[heading]?.by;
  if (!by) return items;
  const compare = (a: string | number, b: string | number) => (typeof a === "number" && typeof b === "number" ? a - b : String(a).localeCompare(String(b), undefined, { numeric: true, sensitivity: "base" }));
  return [...items].sort((a, b) => (desc ? -1 : 1) * compare(by(a), by(b)));
}
