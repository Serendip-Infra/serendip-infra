// The terminal's screen (xterm, ADR 0012), loaded only on the terminal's page.
import { Terminal, type ITheme } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { strictDocument } from "./strictDocument";
import type { ShellSize } from "./shell";

export interface ShellScreen {
  size: () => ShellSize;
  /** Shows output; a promise when there's more waiting than it should take on. */
  write: (output: Uint8Array) => Promise<void> | void;
  focus: () => void;
  /** Also puts the output where a screen reader reads it. */
  readAloud: (on: boolean) => void;
  /** What's shown stays, and nothing can be typed any more. */
  stop: () => void;
  dispose: () => void;
}

export interface ShellScreenEvents {
  /** What goes to the shell. byItself: xterm answered a program, nobody typed it. */
  input: (data: Uint8Array, byItself: boolean) => void;
  resized: () => void;
  /** The person asked for the way out by keyboard: Tab belongs to the shell. */
  leave: () => void;
}

const FONT_PX = 14;
const SCROLLBAR_PX = 14;
/** The server's limit for a side. */
const MAX_SIDE = 1000;
// xterm drops output once 50 MB wait for it, so reading stops long before.
const FULL = 512 << 10;
const ROOM = 128 << 10;
/** What a person does reaches the shell at once, or a moment later (an input method's text). */
const BY_PERSON_MS = 1_000;

function theme(): ITheme {
  const css = getComputedStyle(document.documentElement);
  const v = (name: string) => css.getPropertyValue(name).trim();
  const slider = v("--border-strong");
  return {
    background: v("--surface-sunken"),
    foreground: v("--text"),
    cursor: v("--text"),
    cursorAccent: v("--surface-sunken"),
    selectionBackground: v("--selection"),
    scrollbarSliderBackground: slider,
    scrollbarSliderHoverBackground: slider,
    scrollbarSliderActiveBackground: slider,
  };
}

/** Opens a screen that fills box, and keeps filling it. */
export async function openShellScreen(box: HTMLElement, on: ShellScreenEvents): Promise<ShellScreen> {
  const fontFamily = getComputedStyle(document.documentElement).getPropertyValue("--font-mono").trim() || "monospace";
  // A character is measured once, so its font has to be there.
  await document.fonts?.load(`${FONT_PX}px ${fontFamily}`).catch(() => undefined);

  const term = new Terminal({
    documentOverride: strictDocument(),
    fontFamily,
    fontSize: FONT_PX,
    scrollback: 5_000,
    theme: theme(),
    // A program picks its colours for a dark screen: they stay readable on a light one.
    minimumContrastRatio: 4.5,
  });
  term.open(box);

  function fit() {
    const screen = box.querySelector<HTMLElement>(".xterm-screen");
    if (!screen || screen.offsetWidth === 0 || screen.offsetHeight === 0) return;
    const side = (n: number) => Math.min(MAX_SIDE, Math.max(2, Math.floor(n)));
    const cols = side((box.clientWidth - SCROLLBAR_PX) / (screen.offsetWidth / term.cols));
    const rows = side(box.clientHeight / (screen.offsetHeight / term.rows));
    if (cols !== term.cols || rows !== term.rows) term.resize(cols, rows);
  }
  fit();
  const watch = typeof ResizeObserver === "function" ? new ResizeObserver(fit) : undefined;
  watch?.observe(box);

  // Programs ask a terminal things (where the cursor is), and xterm answers
  // through the same event as typing. Only what follows something a person did
  // here is theirs.
  let person = -Infinity;
  const did = () => void (person = performance.now());
  const signs = ["keydown", "keypress", "input", "paste", "compositionend", "mousedown", "mouseup", "wheel"];
  for (const e of signs) box.addEventListener(e, did, { capture: true, passive: true });
  const send = (data: Uint8Array) => on.input(data, performance.now() - person > BY_PERSON_MS);
  const text = new TextEncoder();
  term.onData((s) => send(text.encode(s)));
  term.onBinary((s) => send(Uint8Array.from(s, (c) => c.charCodeAt(0))));
  term.onResize(on.resized);

  term.attachCustomKeyEventHandler((e) => {
    if (!e.ctrlKey || e.altKey || e.metaKey) return true;
    if (e.shiftKey) {
      if (e.key !== "Enter") return true;
      e.preventDefault();
      if (e.type === "keydown") on.leave();
      return false;
    }
    // The browser copies and pastes, as everywhere else. Without anything
    // selected Ctrl+C stops the program.
    const key = e.key.toLowerCase();
    return !(key === "v" || (key === "c" && term.hasSelection()));
  });
  // The next Ctrl+C is for the program again.
  const copied = () => void setTimeout(() => term.clearSelection());
  box.addEventListener("copy", copied);

  const dark = typeof window.matchMedia === "function" ? window.matchMedia("(prefers-color-scheme: dark)") : undefined;
  const recolour = () => void (term.options.theme = theme());
  dark?.addEventListener("change", recolour);

  let waiting = 0;
  let room: (() => void) | undefined;
  return {
    size: () => ({ cols: term.cols, rows: term.rows }),
    write(output) {
      waiting += output.length;
      term.write(output, () => {
        waiting -= output.length;
        if (waiting <= ROOM) room?.();
      });
      return waiting < FULL ? undefined : new Promise<void>((done) => (room = done));
    },
    focus: () => term.focus(),
    readAloud: (yes) => void (term.options.screenReaderMode = yes),
    stop() {
      term.options.disableStdin = true;
      term.options.cursorBlink = false;
    },
    dispose() {
      watch?.disconnect();
      dark?.removeEventListener("change", recolour);
      for (const e of signs) box.removeEventListener(e, did, { capture: true });
      box.removeEventListener("copy", copied);
      room?.();
      term.dispose(); // takes its style sheets with it
    },
  };
}
