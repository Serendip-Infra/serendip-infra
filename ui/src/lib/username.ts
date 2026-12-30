/** A name's words as a username may hold them: small letters and digits, no accents. */
export const nameWords = (name: string) =>
  name
    .normalize("NFD")
    .toLowerCase()
    .split(/\s+/)
    .map((w) => w.replace(/[^a-z0-9]/g, ""))
    .filter(Boolean);

/**
 * A username for name that isn't in taken: "malith" for Malith de Silva, else
 * "malithds" with the other words' first letters, else that with a number.
 */
export function suggestUsername(name: string, taken: string[]): string {
  const [first, ...rest] = nameWords(name);
  if (!first) return "";
  const short = first.slice(0, 20) + rest.map((w) => w[0]).join("").slice(0, 8);
  const free = (u: string) => u.length >= 3 && !taken.includes(u);
  const found = [first.slice(0, 20), short, (first + rest.join("")).slice(0, 28)].find(free);
  if (found) return found;
  const base = short.length >= 2 ? short : `${short}user`;
  for (let n = 2; ; n++) if (free(`${base}${n}`)) return `${base}${n}`;
}
