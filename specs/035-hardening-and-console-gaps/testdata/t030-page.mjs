// Spec 035 T030: serves a page with xterm under the console's own CSP, read from
// api/hardening.go or CSP in the environment.
//   node t030-page.mjs XTERM_PACKAGE_DIR [port]
// /?mode=plain     xterm as it is
// /?mode=override  with strictDocument only
// /?mode=fixed     with strictDocument and fixXterm
import { createServer } from "node:http";
import { readFileSync } from "node:fs";
import { fixXterm } from "./t030-document.mjs";

const [pkg, port = "18130"] = process.argv.slice(2);
const csp = process.env.CSP ?? readFileSync(new URL("../../../api/hardening.go", import.meta.url), "utf8")
  .match(/const contentSecurityPolicy = ([\s\S]*?)\n\n/)[1].match(/"([^"]*)"/g).map((s) => s.slice(1, -1)).join("");
const xterm = readFileSync(`${pkg}/lib/xterm.mjs`, "utf8");

const main = `
const mode = new URLSearchParams(location.search).get("mode");
const reports = window.reports = [];
document.addEventListener("securitypolicyviolation", (e) => reports.push(e.effectiveDirective + " " + (e.sourceFile || "").split("/").pop()));
const { Terminal } = await import(mode === "fixed" ? "/xterm-fixed.mjs" : "/xterm.mjs");
const { strictDocument } = await import("/document.mjs");
window.dark = { background: "#101418", foreground: "#e8e8e8", red: "#e06c75", selectionBackground: "#3355aa", scrollbarSliderBackground: "#667788" };
window.light = { background: "#ffffff", foreground: "#202020", red: "#b00020", selectionBackground: "#aaccff", scrollbarSliderBackground: "#8899aa" };
const term = window.term = new Terminal({ fontSize: 14, fontFamily: "monospace", theme: dark, scrollback: 500,
  ...(mode === "plain" ? {} : { documentOverride: strictDocument() }) });
const box = document.getElementById("box");
term.open(box);
window.typed = ""; term.onData((d) => { typed += d; });
window.fit = () => {
  const screen = box.querySelector(".xterm-screen");
  const w = screen.offsetWidth / term.cols, h = screen.offsetHeight / term.rows;
  term.resize(Math.floor((box.clientWidth - 14) / w), Math.floor(box.clientHeight / h));
};
new ResizeObserver(() => fit()).observe(box);
const wait = (ms) => new Promise((r) => setTimeout(r, ms));
window.wait = wait;
const write = (s) => new Promise((r) => term.write(s, r));
const hex = (c) => "#" + (c.match(/\\d+/g) || []).slice(0, 3).map((n) => (+n).toString(16).padStart(2, "0")).join("");
const span = (text) => [...box.querySelectorAll(".xterm-rows span")].find((s) => s.textContent.trim() === text);
window.look = async () => {
  const o = {};
  await write("\\x1b[31mred\\x1b[0m \\x1b[38;5;208mp256\\x1b[0m \\x1b[38;2;18;200;86mrgbf\\x1b[0m \\x1b[48;2;90;20;160mrgbb\\x1b[0m " +
    "\\x1b[1mbold\\x1b[0m \\x1b[3mital\\x1b[0m \\x1b[4mline\\x1b[0m \\x1b[7minvr\\x1b[0m\\r\\nplain text to select\\r\\n");
  await wait(150);
  const s = (t) => getComputedStyle(span(t));
  o.red = hex(s("red").color); o.p256 = hex(s("p256").color); o.rgbf = hex(s("rgbf").color); o.rgbb = hex(s("rgbb").backgroundColor);
  o.bold = s("bold").fontWeight; o.italic = s("ital").fontStyle; o.underline = s("line").textDecorationLine; o.inverse = hex(s("invr").color);
  o.cell = Math.round(box.querySelector(".xterm-screen").offsetWidth / term.cols * 100) / 100;
  o.spanDisplay = s("red").display;
  term.options.theme = light; await wait(150);
  o.lightRed = hex(s("red").color); term.options.theme = dark; await wait(100);
  term.options.minimumContrastRatio = 7; await wait(150);
  o.redAtContrast7 = hex(s("red").color); term.options.minimumContrastRatio = 1; await wait(100);
  const before = term.cols + "x" + term.rows;
  box.classList.add("small"); await wait(250); const small = term.cols + "x" + term.rows;
  box.classList.remove("small"); await wait(250);
  o.resize = [before, small, term.cols + "x" + term.rows].join(" ");
  return o;
};
window.scroll = async () => {
  for (let i = 0; i < 100; i++) await write("line " + i + "\\r\\n");
  await wait(150);
  const slider = box.querySelector(".xterm-scrollable-element > .scrollbar > .slider");
  const bottom = term.buffer.active.viewportY; term.scrollToTop(); await wait(200);
  return { slider: slider ? hex(getComputedStyle(slider).backgroundColor) : "none", bottom, top: term.buffer.active.viewportY };
};
const words = (e) => e.textContent.replace(/\\u00a0/g, " ");
window.reader = async () => {
  term.options.screenReaderMode = true; term.scrollToBottom(); await wait(100);
  await wait(1300); await write("spoken words\\r\\n");
  // xterm batches what it tells a screen reader, about once a second.
  let said = false; const heard = new MutationObserver(() => { said ||= words(box.querySelector(".live-region")).includes("spoken words"); });
  heard.observe(box.querySelector(".live-region"), { childList: true, characterData: true, subtree: true });
  await wait(1500); heard.disconnect();
  const tree = box.querySelector(".xterm-accessibility"), live = box.querySelector(".live-region");
  return { rows: tree ? tree.querySelectorAll("[role=listitem]").length : 0, live: live && live.getAttribute("aria-live"),
    said, inTree: !!tree && words(tree).includes("spoken words"),
    label: box.querySelector("textarea").getAttribute("aria-label") };
};
window.target = () => { const r = span("plain text to select") || [...box.querySelectorAll(".xterm-rows > div")].find((d) => d.textContent.includes("plain text"));
  const b = r.getBoundingClientRect(), w = box.querySelector(".xterm-screen").offsetWidth / term.cols, x = box.querySelector(".xterm-screen").getBoundingClientRect().left;
  return { x0: Math.round(x + 1), x1: Math.round(x + w * 10), y: Math.round(b.top + b.height / 2) }; };
window.picked = () => { const d = box.querySelector(".xterm-selection div");
  return { text: term.getSelection(), colour: d ? hex(getComputedStyle(d).backgroundColor) : "none", seen: d ? d.offsetWidth > 20 && d.offsetHeight > 5 : false }; };
window.end = () => { const n = document.adoptedStyleSheets.length; term.dispose(); return { sheetsBefore: n, sheetsAfter: document.adoptedStyleSheets.length }; };
window.ready = true;
`;
const files = {
  "/": ["text/html; charset=utf-8", `<!doctype html><html lang="en"><title>t030</title><link rel="stylesheet" href="/xterm.css"><link rel="stylesheet" href="/page.css"><div id="box"></div><script type="module" src="/main.js"></script></html>`],
  "/page.css": ["text/css", "body{margin:0}#box{width:800px;height:400px}#box.small{width:400px;height:200px}"],
  "/xterm.css": ["text/css", readFileSync(`${pkg}/css/xterm.css`)],
  "/xterm.mjs": ["text/javascript", xterm],
  "/xterm-fixed.mjs": ["text/javascript", fixXterm(xterm)],
  "/document.mjs": ["text/javascript", readFileSync(new URL("./t030-document.mjs", import.meta.url))],
  "/main.js": ["text/javascript", main],
};
createServer((q, s) => {
  const f = files[new URL(q.url, "http://x").pathname];
  s.writeHead(f ? 200 : 404, { "Content-Type": f?.[0] ?? "text/plain", "Content-Security-Policy": csp }).end(f?.[1]);
}).listen(Number(port), "127.0.0.1", () => console.log("CSP:", csp));
