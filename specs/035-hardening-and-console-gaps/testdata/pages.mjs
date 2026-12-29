// Spec 035: opens every page of a real console in headless Chrome, signed in
// as a person, and measures it: requests, repeated requests, time to data,
// passages of 20 words or more, sideways scroll, errors. Used for T001's
// baseline and again after the rebuild.
//   node pages.mjs <outDir> [baseUrl] [--width=1366] [--dark] [--only=/a,/b] [--shots]
//     [--dist=<built console>] [--part=1/3] [--open=<button>] [--api=<url> --routes=<regexp>]
//     [--answers=<file.json>] [--keys]
//     [--axe=<axe.min.js>]
// --dist shows a build that no server embeds yet: the browser gets its files
// under the real address, with the server's own security policy, and every API
// call still goes to the server. --part opens every third page, so three runs
// side by side cover them all. --open presses that button before the
// screenshot, to see its dialog; give it only buttons that ask first.
// --api, with --dist, answers the GETs whose path matches --routes from another
// serendipd: a new build on a copy of the store, for a route the running server
// doesn't have yet. Its key is in API_KEY, which never reaches the page.
// --answers, with --dist, answers GETs from a file, by path: what this store has
// none of (volumes, vaults), without putting anything invented in it.
// --keys uses each page by keyboard alone: what Tab never reaches, what shows no
// focus, and whether a More menu and a dialog open with Enter, close with Escape
// and give the focus back.
// --axe checks each page, its More menu and its --open dialog with axe-core (WCAG 2.2
// A and AA, and its best practices); the file isn't a dependency, give it a copy.
// CDP: the driver file (default ~/.serendip-t018/cdp.mjs), which also knows how
// to sign in to the dev cluster. It never prints the password.
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { extname, join } from "node:path";
import { pathToFileURL } from "node:url";

const [outDir, base = "http://localhost:8088"] = process.argv.slice(2).filter((a) => !a.startsWith("--"));
const opt = Object.fromEntries(process.argv.slice(2).filter((a) => a.startsWith("--")).map((a) => { const [k, ...v] = a.slice(2).split("="); return [k, v.length ? v.join("=") : "yes"]; }));
const width = Number(opt.width ?? 1366);
const { launch, thunderLogin, sleep } = await import(pathToFileURL(process.env.CDP ?? join(homedir(), ".serendip-t018/cdp.mjs")).href);
mkdirSync(outDir, { recursive: true });

const b = await launch({ width, height: 768, port: 9400 + Math.floor(Math.random() * 20000) });
const reqs = new Map();
let errors = [];
b.on((m) => {
  const p = m.params;
  if (m.method === "Network.requestWillBeSent" && /\/v1\//.test(p.request.url)) reqs.set(p.requestId, { key: `${p.request.method} ${new URL(p.request.url).pathname}${new URL(p.request.url).search}`, start: p.timestamp });
  if ((m.method === "Network.loadingFinished" || m.method === "Network.loadingFailed") && reqs.has(p.requestId)) reqs.get(p.requestId).end ??= p.timestamp;
  if (m.method === "Network.responseReceived" && reqs.has(p.requestId)) reqs.get(p.requestId).status = p.response.status;
  // A live stream never ends: it has answered once its first bytes are here.
  if (m.method === "Network.dataReceived" && /follow=true/.test(reqs.get(p.requestId)?.key ?? "")) reqs.get(p.requestId).end ??= p.timestamp;
  if (m.method === "Runtime.exceptionThrown") errors.push(p.exceptionDetails.exception?.description?.split("\n")[0] ?? p.exceptionDetails.text);
  if (m.method === "Runtime.consoleAPICalled" && p.type === "error") errors.push(p.args.map((a) => a.value ?? a.description).join(" ").slice(0, 200));
});
if (opt.dist) {
  const csp = (await fetch(base + "/")).headers.get("content-security-policy");
  if (!csp) throw new Error("the server sent no Content-Security-Policy to copy");
  const types = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".woff2": "font/woff2", ".woff": "font/woff", ".svg": "image/svg+xml" };
  const answers = opt.answers ? JSON.parse(readFileSync(opt.answers, "utf8")) : {};
  b.on((m) => {
    if (m.method !== "Fetch.requestPaused") return;
    const { requestId, request } = m.params, u = new URL(request.url);
    const answer = answers[u.pathname + u.search] ?? answers[u.pathname];
    if (answer && request.method === "GET") return void b.send("Fetch.fulfillRequest", { requestId, responseCode: 200, responseHeaders: [{ name: "Content-Type", value: "application/json" }], body: Buffer.from(JSON.stringify(answer)).toString("base64") });
    if (opt.api && request.method === "GET" && new RegExp(opt.routes).test(u.pathname))
      return void fetch(opt.api + u.pathname + u.search, { headers: { Authorization: `Bearer ${process.env.API_KEY}` } })
        .then(async (r) => b.send("Fetch.fulfillRequest", { requestId, responseCode: r.status, responseHeaders: [{ name: "Content-Type", value: "application/json" }], body: Buffer.from(await r.arrayBuffer()).toString("base64") }))
        .catch(() => b.send("Fetch.failRequest", { requestId, errorReason: "Failed" }));
    const file = join(opt.dist, u.pathname);
    const asset = extname(u.pathname) !== "";
    if (u.origin !== base || /^\/(v1|auth)(\/|$)/.test(u.pathname) || (asset && !existsSync(file))) return void b.send("Fetch.continueRequest", { requestId }).catch(() => {}); // it may be cancelled already
    const from = asset ? file : join(opt.dist, "index.html");
    b.send("Fetch.fulfillRequest", { requestId, responseCode: 200, responseHeaders: [{ name: "Content-Type", value: types[extname(from)] ?? "application/octet-stream" }, { name: "Content-Security-Policy", value: csp }], body: readFileSync(from).toString("base64") });
  });
  await b.send("Fetch.enable", { patterns: [{ urlPattern: base + "/*" }] });
}
const press = async (key, code, text) => {
  await b.send("Input.dispatchKeyEvent", { type: text ? "keyDown" : "rawKeyDown", key, code: key, windowsVirtualKeyCode: code, ...(text ? { text } : {}) });
  await b.send("Input.dispatchKeyEvent", { type: "keyUp", key, code: key, windowsVirtualKeyCode: code });
};
const named = `(e) => (e.getAttribute("aria-label") || e.innerText || e.labels?.[0]?.innerText || e.tagName).trim().replace(/\\s+/g, " ").slice(0, 50)`;
/** Uses the open page by keyboard, and says what went wrong. */
async function byKeyboard() {
  const wrong = [];
  const total = await b.eval(`(() => { document.activeElement?.blur(); getSelection()?.removeAllRanges();
    const all = [...document.querySelectorAll("main a[href], main button, main input, main select, main textarea, main summary")].filter((e) => e.checkVisibility() && !e.disabled && e.tabIndex >= 0 && !(e.type === "radio" && !e.checked));
    window.__want = new Set(all); return all.length; })()`);
  let stops = 0;
  for (let i = 0; i < total + 60; i++) {
    await press("Tab", 9);
    const at = await b.eval(`(() => { const e = document.activeElement, name = ${named}; if (!e || e === document.body) return { out: true };
      window.__want.delete(e); const s = getComputedStyle(e); const seen = (s.outlineStyle !== "none" && parseFloat(s.outlineWidth) > 0) || s.boxShadow !== "none" || (["time", "date", "datetime-local"].includes(e.type) && !e.matches(":focus-visible")) /* on its picker button, where the browser draws the ring */;
      return { name: name(e), seen, left: window.__want.size }; })()`);
    if (at.out) continue;
    stops++;
    if (!at.seen) wrong.push("no visible focus: " + at.name);
    if (at.left === 0) break;
  }
  wrong.push(...(await b.eval(`[...window.__want].filter((e) => e.isConnected).map((e) => "Tab never reaches: " + (${named})(e))`)));
  // A More menu, then each button the page opens a dialog with (--open names it).
  for (const what of ["More", ...(opt.open ? [opt.open] : [])]) {
    const has = await b.eval(`(() => { const e = [...document.querySelectorAll("main button")].find((x) => (${named})(x).startsWith(${JSON.stringify(what)}) && !x.disabled); e?.focus(); window.__opener = e; return !!e; })()`);
    if (!has) continue;
    await press("Enter", 13, "\r");
    await sleep(500);
    const layer = what === "More" ? `document.querySelector("[role=menu]")?.checkVisibility()` : `document.querySelector("dialog[open]")`;
    const inside = what === "More" ? `!!document.activeElement?.closest("[role=menu]")` : `!!document.activeElement?.closest("dialog")`;
    if (!(await b.eval(`!!${layer}`))) { wrong.push(`Enter doesn't open ${what}`); continue; }
    if (!(await b.eval(inside))) wrong.push(`${what}: the focus isn't inside`);
    await press("Escape", 27);
    await sleep(300);
    if (await b.eval(`!!${layer}`)) wrong.push(`Escape doesn't close ${what}`);
    else if (!(await b.eval(`document.activeElement === window.__opener`))) wrong.push(`${what}: the focus isn't given back`);
  }
  return { stops, wrong: [...new Set(wrong)] };
}
/** What axe-core finds on the page as it is now, one line for each rule and element. */
async function byAxe(where) {
  if (!(await b.eval("!!window.axe"))) await b.eval(readFileSync(opt.axe, "utf8") + ";true");
  const found = await b.eval(`axe.run(document, { resultTypes: ["violations"] }).then((r) => r.violations.flatMap((v) => v.nodes.map((n) => v.impact + " " + v.id + (v.tags.includes("best-practice") ? " (best practice)" : "") + ": " + n.target.join(" ") + " | " + n.html.slice(0, 140) + " | " + (n.any[0]?.message ?? n.all[0]?.message ?? n.none[0]?.message ?? "").slice(0, 160))))`);
  return found.map((f) => where + f);
}
try {
  await b.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: opt.dark === undefined ? "light" : "dark" }] });
  await b.goto(base + "/");
  if (!(await b.eval(`!!document.querySelector("input[type=password]")`))) await b.clickText("Sign in").catch(() => {});
  await thunderLogin(b);
  await b.waitFor(`location.origin === ${JSON.stringify(base)}`, 30000);
  // A signed-out page would measure as a very light one: be sure first.
  await b.waitFor(`!!document.querySelector("nav a[href='/projects']")`, 30000);
  await sleep(1500);
  // Real resources to open: the first of each, richest Project first.
  const ids = await b.eval(`(async () => {
    const g = async (p) => { const r = await fetch(p, { headers: { "X-Serendip-Csrf": "1" } }); return r.ok ? ((await r.json()) ?? []) : []; };
    const id = (x) => x?.metadata?.id, own = (x, k) => x?.metadata?.ownerRefs?.find((o) => (o.kind ?? o.Kind) === k)?.id;
    const [projects, apps, comps, deps, envs, secrets, vols, nodes, alerts, incidents, approvals, templates] = await Promise.all(["projects","applications","components","deployments","environments","secrets","volumes","nodes","alerts","incidents","approvals","templates"].map((k) => g("/v1/" + k)));
    const count = (a) => comps.filter((c) => own(c, "Application") === id(a)).length;
    const live = comps.filter((c) => deps.some((d) => JSON.stringify(d).includes(id(c)))), comp = live[0] ?? comps[0];
    const app = apps.find((a) => id(a) === own(comp, "Application")) ?? apps[0];
    const list = (x) => (Array.isArray(x) ? x : x?.items ?? []);
    return { project: own(app, "Project") ?? id(projects[0]), app: id(app), comp: id(comp), env: id(envs[0]), secret: id(secrets[0]), volume: id(list(vols)[0]), node: id(nodes[0]), alert: id(list(alerts)[0]), incident: id(list(incidents)[0]), approval: id(list(approvals)[0]), template: id(list(templates)[0]), deployment: id(deps.find((d) => JSON.stringify(d).includes(id(comp)))),
      vault: id(list(await g("/v1/backupvaults"))[0]), backup: id(list(await g("/v1/recoverypoints"))[0]), platformBackup: id(list(await g("/v1/platformbackup/backups"))[0]), plan: id(list(await g("/v1/topologyplans"))[0]),
      counts: { projects: projects.length, applications: apps.length, components: comps.length, deployments: deps.length, environments: envs.length } };
  })()`);
  writeFileSync(join(outDir, "ids.json"), JSON.stringify(ids, null, 1));
  const lines = opt.only ? opt.only.split(",") : (await import("node:fs")).readFileSync(process.env.PAGES ?? new URL("./t001-addresses.txt", import.meta.url), "utf8").split("\n");
  const rows = [];
  const [part, parts] = (opt.part ?? "1/1").split("/").map(Number);
  for (const raw of lines.map((l) => l.trim()).filter((l) => l && !l.startsWith("#")).filter((_, i) => i % parts === part - 1)) {
    const path = raw.replace(/\{(\w+)\}/g, (_, k) => ids[k] ?? `{${k}}`);
    if (path.includes("{")) { rows.push({ page: raw, skipped: "no such resource on this store" }); continue; }
    reqs.clear(); errors = [];
    const t0 = await b.eval(`(history.pushState(null, "", ${JSON.stringify(path)}), dispatchEvent(new PopStateEvent("popstate")), performance.now())`);
    // Quiet for 400 ms, at most 8 s: the first wave of data is in.
    let quiet = 0;
    for (let i = 0; i < 80 && quiet < 4; i++) { await sleep(100); quiet = [...reqs.values()].every((r) => r.end) ? quiet + 1 : 0; }
    const done = [...reqs.values()].filter((r) => r.end), keys = [...reqs.values()].map((r) => r.key);
    const seen = await b.eval(`(() => { const vis = (e) => e.offsetParent !== null; const words = (s) => s.split(/\\s+/).filter((w) => /[A-Za-z]/.test(w)).length;
      const ps = [...document.querySelectorAll("main p, main li, main dd, main td, main figcaption, .banner")].filter((e) => vis(e) && !e.querySelector("p,li,table"));
      return { title: document.querySelector("h1")?.innerText ?? "", words: words(document.querySelector("main")?.innerText ?? ""), long: ps.filter((e) => words(e.innerText) >= 20).length, passages: ps.filter((e) => words(e.innerText) >= 20).map((e) => e.innerText.slice(0, 160)), height: Math.max(document.documentElement.scrollHeight, document.querySelector("main")?.scrollHeight ?? 0), sideways: document.documentElement.scrollWidth > innerWidth || (document.querySelector("main")?.scrollWidth ?? 0) > (document.querySelector("main")?.clientWidth ?? 0) }; })()`);
    rows.push({ page: raw, ...seen, requests: keys.length, repeated: keys.length - new Set(keys).size, repeats: keys.length > new Set(keys).size ? keys.filter((k, i) => keys.indexOf(k) !== i) : undefined, failures: done.some((r) => r.status >= 400) ? done.filter((r) => r.status >= 400).map((r) => `${r.status} ${r.key}`) : undefined, failed: done.filter((r) => r.status >= 400).length,
      dataMs: done.length ? Math.round((Math.max(...done.map((r) => r.end)) - Math.min(...done.map((r) => r.start))) * 1000) : 0, errors: errors.length ? errors : undefined, t0: undefined });
    if (opt.keys) {
      const k = await byKeyboard();
      console.log(`${raw}: ${k.stops} stops${k.wrong.length ? "\n  " + k.wrong.join("\n  ") : ", nothing wrong"}`);
      continue;
    }
    if (opt.open && !opt.axe) {
      await b.eval(`[...document.querySelectorAll("main button, .top button")].find((x) => (x.innerText.trim().replace(/\\s+/g, " ") || x.getAttribute("aria-label")) === ${JSON.stringify(opt.open)} && !x.disabled)?.click()`);
      await sleep(900);
    }
    if (opt.axe) {
      const found = await byAxe("");
      for (const what of ["More", ...(opt.open ? [opt.open] : [])]) {
        const has = await b.eval(`(() => { const e = [...document.querySelectorAll("main button")].find((x) => (${named})(x).startsWith(${JSON.stringify(what)}) && !x.disabled); e?.click(); return !!e; })()`);
        if (!has) continue;
        await sleep(500);
        found.push(...(await byAxe(`[${what}] `)).filter((f) => !found.includes(f.replace(/^\[.*?\] /, ""))));
        await press("Escape", 27);
        await sleep(300);
      }
      console.log(`${raw}: ${found.length ? "\n  " + found.join("\n  ") : "nothing"}`);
      continue;
    }
    if (opt.shots !== undefined) await b.shot(join(outDir, (raw.replace(/[^A-Za-z0-9]+/g, "_").replace(/^_|_$/g, "") || "home") + ".png"));
  }
  writeFileSync(join(outDir, opt.part ? `pages-${part}.json` : "pages.json"), JSON.stringify(rows, null, 1));
  console.table(rows.map(({ page, title, words, long, height, sideways, requests, repeated, failed, dataMs, errors, skipped }) => ({ page, title: (title ?? skipped ?? "").slice(0, 24), words, long, height, sideways, requests, repeated, failed, dataMs, errors: errors?.length })));
} catch (e) {
  console.log("ERR", e.message, await b.url().catch(() => ""));
  process.exitCode = 1;
} finally {
  await b.close();
}
