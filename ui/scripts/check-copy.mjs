// Fails when a console text runs to 20 words or more (spec 035, criterion
// 26): people read about a fifth of a long page, so it's cut, or moved into
// an Expand. What must be said at length, a warning about losing data or
// about security, is in copy-exceptions.json with its reason; one that no
// longer matches a text fails too, so the list stays true.
//   node scripts/check-copy.mjs [src] [exceptions.json]
// It reads the source with Vite's own parser. A text is what one person can
// see at once: of an either/or, the longer side. Texts inside a closed
// Expand or details are left out: the reader asked for them.
import { readdirSync, readFileSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { parseSync } from "vite";

const LIMIT = 20;
const here = dirname(fileURLToPath(import.meta.url));
const src = resolve(process.argv[2] ?? join(here, "../src"));
const exceptions = JSON.parse(readFileSync(resolve(process.argv[3] ?? join(here, "../copy-exceptions.json")), "utf8"));

const files = (d) => readdirSync(d, { withFileTypes: true }).flatMap((e) => (e.isDirectory() ? files(join(d, e.name)) : /\.tsx?$/.test(e.name) && !/\.test\./.test(e.name) ? [join(d, e.name)] : []));
const squash = (s) => s.replace(/\s+/g, " ").trim();
const words = (s) => s.split(/\s+/).filter((w) => /[A-Za-z]/.test(w)).length;
const longest = (all) => all.reduce((a, b) => (words(b) > words(a) ? b : a), "");

// Elements that run on in their sentence. Any other one is a text of its own.
const inline = new Set(["span", "strong", "em", "b", "i", "a", "code", "time", "Link", "SafeLink", "StatusText"]);
const ownLine = /\b(cell-detail|field-hint|field-error)\b/;
const tag = (n) => n.openingElement?.name?.name ?? n.openingElement?.name?.property?.name ?? "";
const attr = (n, name) => n.openingElement.attributes.find((x) => x.type === "JSXAttribute" && x.name.name === name);
const runsOn = (n) => inline.has(tag(n)) && !ownLine.test(attr(n, "className")?.value?.value ?? "");
const folded = (n) => (tag(n) === "Expand" || tag(n) === "details") && !attr(n, "open");

/** The text n shows at most. Elements that are texts of their own aren't part of it. */
function text(n) {
  switch (n?.type) {
    case "JSXText":
      return n.value;
    case "Literal":
      return typeof n.value === "string" ? n.value : "";
    case "TemplateLiteral":
      return n.quasis.map((q, i) => q.value.cooked + (n.expressions[i] ? text(n.expressions[i]) || "…" : "")).join("");
    case "BinaryExpression":
      return n.operator === "+" ? text(n.left) + text(n.right) : "";
    case "JSXExpressionContainer":
    case "ParenthesizedExpression":
      return text(n.expression) || (n.expression.type === "JSXEmptyExpression" ? "" : "…");
    case "JSXElement":
      return runsOn(n) ? n.children.map(text).join("") : " ";
    case "JSXFragment":
      return n.children.map(text).join("");
    case "ConditionalExpression":
      return longest([text(n.consequent), text(n.alternate)]);
    case "LogicalExpression":
      return n.operator === "&&" ? text(n.right) : longest([text(n.left), text(n.right)]);
    default:
      return "";
  }
}

const found = [];
for (const f of files(src).sort()) {
  const code = readFileSync(f, "utf8");
  const { program, errors } = parseSync(f, code, { lang: f.endsWith("x") ? "tsx" : "ts" });
  if (errors.length) throw new Error(`${f}: ${errors[0].message}`);
  const file = relative(src, f).replaceAll("\\", "/");
  const add = (n, t) => words(t) >= LIMIT && found.push({ file, line: code.slice(0, n.start).split("\n").length, text: squash(t), words: words(t) });
  // counted: n's words are already part of the text around it.
  (function walk(n, counted) {
    if (!n || typeof n !== "object") return;
    if (Array.isArray(n)) return n.forEach((x) => walk(x, counted));
    if (n.type === "ImportDeclaration") return;
    if (n.type === "JSXElement") {
      walk(n.openingElement.attributes, false);
      if (folded(n)) return;
      const own = !(counted && runsOn(n));
      if (own) add(n, n.children.map(text).join(""));
      return walk(n.children, true);
    }
    if (n.type === "JSXFragment") {
      if (!counted) add(n, text(n));
      return walk(n.children, true);
    }
    if (n.type === "JSXExpressionContainer") return walk(n.expression, counted);
    if (n.type === "ConditionalExpression" || n.type === "LogicalExpression") {
      // Each side can be shown, so each is held to the limit by itself.
      if (counted) for (const side of [n.consequent, n.alternate, n.left, n.right]) if (side && side !== n.test) add(side, text(side).trim() && side.type !== "JSXElement" ? text(side) : "");
      for (const k of ["test", "consequent", "alternate", "left", "right"]) if (n[k]) walk(n[k], counted && k !== "test");
      return;
    }
    if (n.type === "Literal" || n.type === "TemplateLiteral" || (n.type === "BinaryExpression" && n.operator === "+")) {
      if (!counted) add(n, text(n));
      if (n.type === "TemplateLiteral") n.expressions.forEach((x) => walk(x, true));
      return;
    }
    for (const [k, v] of Object.entries(n)) if (k !== "type" && k !== "start" && k !== "end" && k !== "typeAnnotation") walk(v, false);
  })(program.body, false);
}

// One text can be met twice, from the element and from the string in it.
const seen = new Map();
for (const p of found) if (!seen.has(`${p.file}|${p.text}`)) seen.set(`${p.file}|${p.text}`, p);
const texts = [...seen.values()].filter((p) => ![...seen.values()].some((o) => o !== p && o.file === p.file && o.line <= p.line && o.text.length > p.text.length && o.text.includes(p.text)));
const used = new Set();
const over = texts.filter((p) => {
  const e = exceptions.find((x) => x.file === p.file && p.text.startsWith(x.starts));
  if (e) used.add(e);
  return !e;
});
const stale = exceptions.filter((e) => !used.has(e));
const vague = exceptions.filter((e) => !e.why?.trim());
for (const p of over) console.error(`${p.file}:${p.line}: ${p.words} words: ${p.text}`);
for (const e of stale) console.error(`copy-exceptions.json: nothing of ${LIMIT} words or more in ${e.file} starts with "${e.starts}"; take it out`);
for (const e of vague) console.error(`copy-exceptions.json: "${e.starts}" has no reason`);
console.log(`texts of ${LIMIT} words or more: ${over.length} to cut, ${used.size} excepted`);
if (over.length || stale.length || vague.length) process.exit(1);
