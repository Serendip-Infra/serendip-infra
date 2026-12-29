// Spec 035 T001: lists what the console offers, read from its source with
// Vite's own parser: per file, the headings, buttons, fields, links, API
// calls and long passages. Run before the rebuild and after it, and compare.
//   node specs/035-hardening-and-console-gaps/testdata/t001-inventory.mjs [ui/src] > out.json
import { readdirSync, readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const ui = resolve(here, "../../../ui");
const src = resolve(process.argv[2] ?? join(ui, "src"));
const { parseSync } = await import(pathToFileURL(createRequire(join(ui, "package.json")).resolve("vite")).href);

const files = (d) => readdirSync(d, { withFileTypes: true }).flatMap((e) => (e.isDirectory() ? files(join(d, e.name)) : /\.tsx?$/.test(e.name) && !/\.test\./.test(e.name) ? [join(d, e.name)] : []));
const squash = (s) => s.replace(/\s+/g, " ").trim();
const words = (s) => s.split(/\s+/).filter((w) => /[A-Za-z]/.test(w)).length;

// The text a node shows. An expression becomes {…}, and the strings inside
// it are listed on their own, so nothing said on a condition is lost.
function text(n) {
  if (!n) return "";
  switch (n.type) {
    case "JSXText":
      return n.value;
    case "Literal":
      return typeof n.value === "string" ? n.value : "";
    case "TemplateLiteral":
      return n.quasis.map((q) => q.value.cooked).join("{…}");
    case "JSXExpressionContainer": {
      const t = text(n.expression);
      return t || (n.expression.type === "JSXEmptyExpression" ? "" : "{…}");
    }
    case "JSXElement":
    case "JSXFragment":
      return n.children.map(text).join("");
    case "ConditionalExpression":
      return [text(n.consequent), text(n.alternate)].filter(Boolean).join(" / ");
    case "LogicalExpression":
      return [n.operator === "&&" ? "" : text(n.left), text(n.right)].filter(Boolean).join(" / ");
    default:
      return "";
  }
}
const tag = (n) => (n.openingElement?.name?.name ?? n.openingElement?.name?.property?.name ?? "");
const attr = (n, name) => {
  const a = n.openingElement?.attributes?.find((x) => x.type === "JSXAttribute" && x.name.name === name);
  return a ? squash(text(a.value)) || "{…}" : undefined;
};
const blocks = new Set(["p", "li", "dd", "Notice", "Banner", "EmptyState", "span", "div", "td", "small", "figcaption", "summary", "label"]);
const heads = new Set(["h1", "h2", "h3", "h4", "legend", "caption"]);

const out = {};
for (const f of files(src).sort()) {
  const code = readFileSync(f, "utf8");
  const { program, errors } = parseSync(f, code, { lang: f.endsWith("x") ? "tsx" : "ts" });
  if (errors.length) throw new Error(`${f}: ${errors[0].message}`);
  const r = { headings: new Set(), actions: new Set(), fields: new Set(), links: new Set(), api: new Set(), calls: new Set(), passages: new Set() };
  const line = (n) => code.slice(0, n.start).split("\n").length;
  (function walk(n, inPassage) {
    if (!n || typeof n !== "object") return;
    if (Array.isArray(n)) return n.forEach((x) => walk(x, inPassage));
    if (n.type === "JSXElement") {
      const t = tag(n), body = squash(text(n));
      if (heads.has(t) && body) r.headings.add(body);
      for (const a of ["title", "caption", "heading"]) if (attr(n, a) && attr(n, a) !== "{…}") r.headings.add(attr(n, a));
      if (/button|Action|Confirm|Guarded/i.test(t)) r.actions.add(squash(`${body || attr(n, "label") || attr(n, "aria-label") || attr(n, "confirm") || "{…}"}`));
      if (/Field$|Editor$|^input$|^select$|^textarea$/.test(t)) r.fields.add(attr(n, "label") ?? attr(n, "aria-label") ?? attr(n, "name") ?? "{…}");
      for (const a of ["to", "href"]) if (attr(n, a)) r.links.add(attr(n, a));
      if (blocks.has(t) && words(body) >= 20 && !inPassage) {
        r.passages.add(`${line(n)}: ${body}`);
        inPassage = true;
      }
    }
    if (n.type === "CallExpression" || n.type === "ObjectExpression" || n.type === "JSXElement") {
      // A request: apiFetch("POST", path), { method: "PUT", path }, <ApiEquivalent method path>.
      let method, path;
      if (n.type === "CallExpression") {
        const [a, b] = n.arguments.map((x) => squash(text(x)));
        const fn = n.callee.name ?? "";
        if (/^(GET|POST|PUT|DELETE)$/.test(a ?? "")) [method, path] = [a, b];
        else if (/^api(List|Page|Document|Stream)|^streamLogs/.test(fn)) [method, path] = ["GET", a];
        else if (fn === "apiDelete") [method, path] = ["DELETE", a];
      } else if (n.type === "ObjectExpression") {
        const v = (k) => squash(text(n.properties.find((q) => (q.key?.name ?? q.key?.value) === k)?.value));
        [method, path] = [v("method"), v("path")];
      } else [method, path] = [attr(n, "method"), attr(n, "path")];
      if (/^(GET|POST|PUT|DELETE)/.test(method ?? "") && path) r.calls.add(`${method} ${path.split("?")[0].replaceAll("{…}", "{x}")}`);
    }
    if ((n.type === "Literal" && typeof n.value === "string") || n.type === "TemplateLiteral") {
      const t = squash(text(n));
      if (/^\/(v1|auth)\//.test(t)) r.api.add(t.split("?")[0].replaceAll("{…}", "{x}"));
      else if (!inPassage && words(t) >= 20) r.passages.add(`${line(n)}: ${t}`);
    }
    for (const k in n) if (k !== "type" && k !== "start" && k !== "end" && k !== "parent") walk(n[k], inPassage);
  })(program, false);
  const o = Object.fromEntries(Object.entries(r).filter(([, s]) => s.size).map(([k, s]) => [k, [...s]]));
  if (Object.keys(o).length) out[relative(src, f).replaceAll("\\", "/")] = o;
}
console.log(JSON.stringify(out, null, 1));
