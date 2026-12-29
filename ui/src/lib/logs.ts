// An app's log lines as one list (spec 035 item 54): live and stored ones
// joined, a stack trace kept as one entry, and each line's level read from
// its own words. Nothing here is invented: a line that doesn't say how bad
// it is has no level.
import type { LogLine } from "../api/types";

export type Level = "error" | "warn" | "";

/** Colour codes a terminal would use, which only get in the way here. */
const colours = new RegExp(String.fromCharCode(27) + "\\[[0-9;]*m", "g");
export const plain = (s: string) => s.replace(colours, "");

function named(v: unknown): Level | undefined {
  if (typeof v === "number") return v >= 50 ? "error" : v >= 40 ? "warn" : ""; // pino and bunyan
  if (typeof v !== "string") return undefined;
  if (/^(err|error|fatal|panic|crit|critical|emerg|emergency|alert|severe)$/i.test(v)) return "error";
  return /^warn(ing)?$/i.test(v) ? "warn" : "";
}

/** How bad a line says it is. */
export function levelOf(line: string): Level {
  const s = plain(line);
  if (/^\s*\{/.test(s)) {
    try {
      const o = JSON.parse(s) as Record<string, unknown>;
      return named(o.level ?? o.severity ?? o.lvl ?? o.loglevel) ?? "";
    } catch {
      // Not JSON after all.
    }
  }
  const pair = /\b(?:level|lvl|severity)=["']?(\w+)/i.exec(s);
  if (pair) return named(pair[1]) ?? "";
  // A web server's access line: its status says it, not the words in its address.
  const status = /" (\d{3}) (?:\d+|-)(?: |$)/.exec(s);
  if (status) return Number(status[1]) >= 500 ? "error" : "";
  const klog = /^([EFW])\d{4} \d\d:/.exec(s);
  if (klog) return klog[1] === "W" ? "warn" : "error";
  const head = s.slice(0, 160);
  if (/\b(ERROR|FATAL|PANIC|CRITICAL|SEVERE|EMERG)\b/.test(head) || /\[(error|err|fatal|crit|emerg|alert)\]/i.test(head)) return "error";
  if (/^\s*(?:npm )?(?:err!|error|fatal|panic)\b[:! ]/i.test(head) || /\b\w*(?:Error|Exception)(?: \[\w+\])?:/.test(head) || /^Traceback \(most recent/.test(head)) return "error";
  if (/\bWARN(ING)?\b/.test(head) || /\[warn(ing)?\]/i.test(head) || /^\s*(?:npm )?warn(ing)?\b[: ]/i.test(head)) return "warn";
  return "";
}

/** One line, with what belongs to it: a stack trace's own lines. */
export interface Entry {
  kind: "line";
  at: number;
  time: string;
  instance: string;
  text: string;
  /** The lines after the first. */
  more: string[];
  level: Level;
  source: "app" | "build";
}

const entries = new WeakMap<LogLine, Entry>();
const goesOn = (l: LogLine) => /^\s+\S/.test(l.line) || /^(Caused by: |\.\.\. \d+ more)/.test(l.line);

/** Lines, oldest first, as entries. A line gives the same entry each time, so what's on screen stays put. */
export function toEntries(lines: LogLine[], source: Entry["source"] = "app"): Entry[] {
  const out: Entry[] = [];
  const last = new Map<string, { first: LogLine; more: string[]; at: number }>();
  const order: Array<{ first: LogLine; more: string[]; at: number }> = [];
  for (const l of lines) {
    if (plain(l.line).trim() === "") continue; // an empty line says nothing
    const at = Date.parse(l.time);
    const before = last.get(l.instance);
    if (before && goesOn(l) && at - before.at < 2_000) {
      before.more.push(plain(l.line));
      continue;
    }
    const open = { first: l, more: [], at };
    last.set(l.instance, open);
    order.push(open);
  }
  for (const { first, more, at } of order) {
    let e = entries.get(first);
    if (!e || e.more.length !== more.length || e.source !== source) {
      const text = plain(first.line);
      e = { kind: "line", at, time: first.time, instance: first.instance, text, more, level: levelOf(text), source };
      entries.set(first, e);
    }
    out.push(e);
  }
  return out;
}

/** A stored line's time is when it was collected, a little after the app wrote it. */
const EARLY = 1_000;
export const STORED_LATE = 15_000;

/**
 * Stored and live lines as one list, oldest first. A line in both is shown
 * once, with the time the app wrote it: they're told by their words and
 * instance, one for one, as the times differ.
 */
export function merge(stored: LogLine[], live: LogLine[]): LogLine[] {
  const waiting = new Map<string, number[]>();
  for (const l of live) {
    const key = `${l.instance}\n${l.line}`;
    const at = Date.parse(l.time);
    const list = waiting.get(key);
    if (list) list.push(at);
    else waiting.set(key, [at]);
  }
  const both = stored.filter((s) => {
    const list = waiting.get(`${s.instance}\n${s.line}`);
    if (!list) return true;
    const t = Date.parse(s.time);
    const i = list.findIndex((at) => t >= at - EARLY && t <= at + STORED_LATE);
    if (i < 0) return true;
    list.splice(i, 1);
    return false;
  });
  return [...both, ...live].map((l) => ({ l, at: Date.parse(l.time) })).sort((a, b) => a.at - b.at).map((x) => x.l);
}

export interface Bar {
  from: number;
  to: number;
  lines: number;
  errors: number;
}

/** How many lines, and errors among them, in each of n equal parts of a time. */
export function bars(list: Array<{ at: number; level: Level }>, from: number, to: number, n: number): Bar[] {
  const width = (to - from) / n;
  const out = Array.from({ length: n }, (_, i): Bar => ({ from: from + i * width, to: from + (i + 1) * width, lines: 0, errors: 0 }));
  for (const e of list) {
    if (e.at < from || e.at > to) continue;
    const b = out[Math.min(n - 1, Math.floor((e.at - from) / width))]!;
    b.lines++;
    if (e.level === "error") b.errors++;
  }
  return out;
}

/** What a line's own link holds: when, and which of the lines then. Not its words, which an address mustn't carry. */
export function lineKey(e: Entry): string {
  let h = 5381;
  for (const c of `${e.instance}\n${e.text}`) h = ((h * 33) ^ c.charCodeAt(0)) >>> 0;
  return `${e.at}-${h.toString(36)}`;
}

/** When a linked line was written, in ms. */
export const lineTime = (key: string) => Number(key.split("-")[0]) || 0;

/** The line a link means: the nearest one with the same words, as its time may be the stored one now. */
export function findLine(list: Entry[], key: string): Entry | undefined {
  const [at, h] = key.split("-") as [string, string?];
  return list
    .filter((e) => Math.abs(e.at - Number(at)) <= STORED_LATE && lineKey(e).endsWith(`-${h}`))
    .sort((a, b) => Math.abs(a.at - Number(at)) - Math.abs(b.at - Number(at)))[0];
}

/**
 * The lines that say the most about a failure: the last few different
 * errors, or without any the last things it said. Only from the instances
 * that fail, when they're known: an older version's errors are another matter.
 */
export function telling(all: Entry[], failing: string[] = [], n = 4): Entry[] {
  const theirs = all.filter((e) => failing.includes(e.instance));
  const list = theirs.length > 0 ? theirs : all;
  const seen = new Set<string>();
  const pick = (from: Entry[]) => {
    const out: Entry[] = [];
    for (let i = from.length - 1; i >= 0 && out.length < n; i--) {
      // The same thing said again, with other numbers in it, is one thing.
      const words = from[i]!.text.replace(/\d+/g, "0");
      if (seen.has(words)) continue;
      seen.add(words);
      out.unshift(from[i]!);
    }
    return out;
  };
  const bad = list.filter((e) => e.level === "error");
  return bad.length > 0 ? pick(bad) : pick(list.slice(-20));
}
