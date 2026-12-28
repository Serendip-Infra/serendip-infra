// Two corrections to xterm 6.0.0, made while the console is built (ADR 0012's
// amendment). It takes a document of our own (src/lib/strictDocument.ts), which
// keeps it within the console's CSP, but ignores it in two places. The first is
// fixed in 6.1.0-beta.340 (CoreBrowserTerminal.ts), the second isn't
// (DomRenderer.ts). Each must match exactly once, so another version stops the
// build: check it with specs/035-hardening-and-console-gaps/testdata/t030-browser.mjs.
import type { Plugin } from "vite";

const fixes: Array<[string, string]> = [
  [`this._document??typeof window<"u"?window.document:null`, `this._document??(typeof window<"u"?window.document:null)`],
  [`createInstance(Vt,document)`, `createInstance(Vt,this._document)`],
];

export function fixXterm(code: string): string {
  for (const [from, to] of fixes) {
    if (code.split(from).length !== 2) throw new Error(`xterm: expected exactly one ${from}`);
    code = code.replace(from, () => to);
  }
  return code;
}

export function xtermPlugin(): Plugin {
  let building = false;
  let fixed = false;
  return {
    name: "serendip-xterm",
    configResolved: (c) => void (building = c.command === "build"),
    transform(code, id) {
      if (!/\/@xterm\/xterm\/lib\/xterm\.mjs(\?v=|$)/.test(id.replaceAll("\\", "/"))) return undefined;
      fixed = true;
      return { code: fixXterm(code), map: null };
    },
    buildEnd(err) {
      if (building && !err && !fixed) throw new Error("xterm wasn't corrected: it's loaded from another file now");
    },
  };
}
