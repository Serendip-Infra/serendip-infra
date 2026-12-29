// Spec 035 T018: the Must journeys on a real serendipd and cluster, by
// clicking alone: every step presses something on the page, as a person
// would, from Home (an alert's link for journey 3). It makes one Project of
// its own, and deletes it in journey 10, through the console.
//   node t018-journeys.mjs [--base=http://localhost:8088] [--shots=<dir>] [--width=1366] [--dark]
// Not walked: setting a secret's value in J5, which t034-secrets.mjs does. It
// never prints the password.
import { mkdirSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const opt = Object.fromEntries(process.argv.slice(2).map((a) => { const [k, ...v] = a.slice(2).split("="); return [k, v.length ? v.join("=") : "yes"]; }));
const base = opt.base ?? "http://localhost:8088", width = Number(opt.width ?? 1366);
const name = `t018-${Date.now().toString(36)}`;
const { launch, thunderLogin, sleep } = await import(pathToFileURL(process.env.CDP ?? join(homedir(), ".serendip-t018/cdp.mjs")).href);
if (opt.shots) mkdirSync(opt.shots, { recursive: true });
const b = await launch({ width, height: 844, port: 9400 + Math.floor(Math.random() * 20000) });
if (opt.dark) await b.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: "dark" }] });
const errors = [], failed = [];
b.on((m) => { if (m.method === "Runtime.exceptionThrown") errors.push(m.params.exceptionDetails.exception?.description?.split("\n")[0] ?? m.params.exceptionDetails.text); });
let clicks = 0, n = 0;
const shot = (what) => (opt.shots ? b.shot(join(opt.shots, `${String(++n).padStart(2, "0")}-${what}.png`)) : undefined);
const check = (what, good, detail = "") => { console.log(`${good ? "PASS" : "FAIL"} ${what}${detail ? `: ${detail}` : ""}`); if (!good) failed.push(what); };
const J = JSON.stringify;
// What a person can press: seen, enabled, the topmost dialog's own if one is open.
const pick = (want, where) => `(() => { const top = [...document.querySelectorAll("dialog[open], [role=dialog]")].pop(); const root = top ?? document.querySelector(${J(where)}) ?? document;
  const own = (e) => (e.getAttribute("aria-label") ?? e.innerText).replace(/\\s+/g, " ").trim(); const want = ${want instanceof RegExp ? want : J(want)};
  const hits = [...root.querySelectorAll("a[href], button, summary, [role=menuitem]")].filter((e) => e.checkVisibility() && !e.disabled && e.getAttribute("aria-disabled") !== "true");
  const el = want instanceof RegExp ? hits.find((e) => want.test(own(e))) : hits.find((e) => own(e) === want); return el; })()`;
async function click(want, where = "body", ms = 20000) {
  await b.waitFor(`!!${pick(want, where)}`, ms);
  await b.eval(`${pick(want, where)}.click()`);
  clicks++;
  await sleep(250);
}
const menu = async (label) => {
  if (width < 700) await click(/^(Open )?menu$/i);
  await click(label, "nav");
};
const main = () => b.eval(`(document.querySelector("dialog[open], [role=dialog]") ?? document.querySelector("main")).innerText.replace(/\\s+/g, " ")`);
const says = (t, ms = 20000) => b.waitFor(`document.body.innerText.replace(/\\s+/g, " ").includes(${J(t)})`, ms);
const get = (p) => b.eval(`fetch(${J(p)}, { headers: { "X-Serendip-Csrf": "1" } }).then(async (r) => ({ status: r.status, body: await r.json().catch(() => null) }))`);
const home = async () => { await b.goto(base + "/"); await b.waitFor(`!!document.querySelector("main h1") && !/loading/i.test(document.querySelector("main").innerText)`, 30000); clicks = 0; };
const choose = (sel, text) => b.eval(`(() => { const e = document.querySelector(${J(sel)}), o = [...e.options].find((x) => x.text === ${J(text)}); if (!o) throw new Error("no option " + ${J(text)} + " in " + [...e.options].map((x) => x.text)); Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value").set.call(e, o.value); e.dispatchEvent(new Event("change", { bubbles: true })); })()`);
let project;
try {
  await b.goto(base + "/");
  if (!(await b.eval(`!!document.querySelector("input[type=password]")`))) await b.clickText("Sign in").catch(() => {});
  await thunderLogin(b);
  await b.waitFor(`!!document.querySelector("main h1")`, 30000);

  // J8, and where every other journey starts.
  await home();
  const h1 = await b.eval(`document.querySelector("main h1").innerText`);
  check("J8: Home says at once whether anything needs me", /need|All good/i.test(h1), h1);
  await shot("home");

  // J1
  const t0 = Date.now(), at = () => `${((Date.now() - t0) / 1000).toFixed(0)} s`;
  await click("New project", "main");
  await b.waitFor(`!!document.querySelector("#project-name")`);
  await b.fill("#project-name", name);
  await click("Create project");
  await b.waitFor(`!!document.querySelector("#comp-image")`, 30000);
  // Addresses say names (spec item 50); the API wants the ID.
  project = (await get("/v1/projects")).body.find((p) => p.metadata.name === name).metadata.id;
  await b.fill("#comp-name", "web");
  await b.fill("#comp-image", "nginx:1.27-alpine");
  await b.fill("#app-port", "80");
  await click("Create and deploy");
  await says("web is running.", 290000);
  check("J1: a first app, from Home to running", clicks <= 4 && Date.now() - t0 < 300000, `${clicks} clicks, ${at()}`);
  await shot("first-app");

  // J2: a new version, looked at in development, then promoted.
  await home();
  await click(new RegExp(`^${name}`), "main");
  await click(/^web in development/, "main");
  await menu("Settings");
  await click("Configuration", "main");
  await b.waitFor(`!!document.querySelector("#comp-image")`);
  await b.fill("#comp-image", "nginx:1.28-alpine");
  await click("Save changes");
  await menu("Overview");
  await b.waitFor(`/Version\\s+2(\\s|$)/.test(document.querySelector("main").innerText) && [...document.querySelectorAll("main [role=status]")].some((e) => /Running/.test(e.innerText))`, 180000);
  await click("Promote to production", "main");
  await b.waitFor(`!!document.querySelector("dialog[open], [role=dialog]")`);
  const said = await main();
  check("J2: the confirmation says from, to and version", /development/.test(said) && /production/.test(said) && /version 2/i.test(said));
  await shot("promote");
  await click("Promote to production");
  await menu("Deployments");
  const inProd = `(async () => { const o = await (await fetch("/v1/projects/${project}/overview", { headers: { "X-Serendip-Csrf": "1" } })).json(); const p = o.environments.find((e) => e.name === "production"), d = o.deployments.find((x) => x.environment === p.id); return d?.version === 2 && d.ready?.status === "True"; })()`;
  await b.waitFor(inProd, 180000);
  check("J2: version 2 runs in production", true, at());
  await shot("deployments");

  // J4 (added in T039, after T023): who changed this app, and what.
  await home();
  await click(new RegExp(`^${name}`), "main");
  await menu("Activity");
  const entry = `[...document.querySelectorAll("main table a[href], main table button")].find((e) => e.checkVisibility() && /(Promoted|Changed|Updated|Deployed).*web/.test(e.innerText))`;
  await b.waitFor(`!!${entry}`, 30000);
  await b.eval(`${entry}.click()`);
  clicks++;
  await b.waitFor(`/What changed|Made with/.test(document.querySelector("main").innerText)`, 20000);
  const who = await main();
  check("J4: who changed it, and what, from Home", clicks <= (width < 700 ? 4 : 3) && /Who (\S+ )?(You|admin)\b/.test(who), `${clicks} clicks, ${/What changed|Made with/.exec(who)[0].toLowerCase()} is shown`);
  await shot("activity");

  // J3: from a message's link to the right logs.
  // A resolved alert's page has the same way on, when none is firing.
  const known = [];
  for (const state of ["firing", "resolved"]) { const l = (await get(`/v1/alerts?state=${state}&limit=50`)).body; known.push(...(l?.items ?? l ?? [])); }
  const comps = new Set(((await get("/v1/components")).body ?? []).map((c) => c.metadata.id));
  const firing = known.filter((a) => comps.has(a.spec?.componentId));
  if (firing.length === 0) console.log("SKIP J3: this store has no alert about an app that's still here");
  else {
    await b.goto(`${base}/alerts/${firing[0].metadata.id}`);
    clicks = 0;
    await b.waitFor(`!!document.querySelector("main h1, main h2")`);
    await shot("alert");
    await b.waitFor(`!![...document.querySelectorAll("a.button--primary")].find((e) => e.checkVisibility())`);
    await b.eval(`[...document.querySelectorAll("a.button--primary")].find((e) => e.checkVisibility()).click()`);
    clicks++;
    await sleep(1200);
    if (!/\/logs/.test(await b.url())) await click("Logs", "main");
    await b.waitFor(`location.pathname.endsWith("/logs")`);
    const u = new URL(await b.url());
    check("J3: from the alert to its app's logs, in its environment", clicks <= 3 && !!u.searchParams.get("env"), `${clicks} clicks`);
    await sleep(1500);
    await shot("logs");
  }

  // J5, the part that's here: the project's secrets, and what to do when there are none.
  await home();
  await click(new RegExp(`^${name}`), "main");
  await menu("Secrets");
  await b.waitFor(`/Secrets/.test(document.querySelector("main h1")?.innerText ?? "")`);
  check("J5: a project's secrets, from Home", clicks <= (width < 700 ? 3 : 2), `${clicks} clicks`);
  await shot("secrets");

  // J7
  await home();
  await click(new RegExp(`^${name}`), "main");
  await click("development", "main");
  await menu("Settings");
  await click("Access control", "main");
  await click("Give access", "main");
  await b.waitFor(`!!document.querySelector("#ra-type")`);
  await choose("#ra-type", "Group");
  await b.fill("#ra-principal", "t018-testers");
  await choose("#ra-role", "Reader");
  await says("will be Reader in", 10000);
  const scope = await b.eval(`[...document.querySelectorAll("[role=dialog] [role=status], dialog [role=status]")].map((e) => e.innerText).find((t) => /will be/.test(t))`);
  check("J7: it names the scope before it's given", /development/.test(scope) && !/production/.test(scope), scope);
  await shot("give-access");
  await click("Give access");
  await b.waitFor(`!document.querySelector("dialog[open], [role=dialog]") && document.querySelector("main").innerText.includes("t018-testers")`);
  check("J7: the group is on the list", true);
  await shot("access");

  // J9
  await home();
  await click(new RegExp(`^${name}`), "main");
  await menu("Costs");
  await b.waitFor(`/Costs/.test(document.querySelector("main h1")?.innerText ?? "")`);
  await sleep(1500);
  check("J9: a project's costs, from Home", clicks <= (width < 700 ? 3 : 2), `${clicks} clicks`);
  await shot("costs");

  // Criterion 23: the fewest links from Home to each place, inside this Project.
  // Not on a phone, where the menu's links are behind one more tap.
  const P = `/projects/${name}`;
  const want = { "an app's logs": /\/apps\/web\/logs$/, "its last deployment": /\/apps\/web(\/deployments)?$/, "a project's secrets": /^\/projects\/[^/]+\/secrets$/, "a project's costs": /^\/projects\/[^/]+\/costs$/ };
  const far = new Map([["/", 0]]);
  for (const queue = width < 700 ? [] : ["/"]; queue.length > 0; ) {
    const from = queue.shift(), d = far.get(from);
    if (d >= 3) continue;
    await b.eval(`(history.pushState(null, "", ${J(from)}), dispatchEvent(new PopStateEvent("popstate")))`);
    await b.waitFor(`!!document.querySelector("main h1")`, 15000);
    await sleep(700);
    const links = await b.eval(`[...document.querySelectorAll("a[href]")].filter((e) => e.checkVisibility()).map((e) => new URL(e.href)).filter((u) => u.origin === location.origin).map((u) => u.pathname)`);
    for (const l of new Set(links)) if (l.startsWith(P) && !far.has(l)) { far.set(l, d + 1); queue.push(l); }
  }
  for (const [what, places] of width < 700 ? [] : Object.entries(want)) {
    const best = Math.min(99, ...[...far].filter(([p]) => places.test(p)).map(([, d]) => d));
    check(`criterion 23: ${what}`, best <= 3, `${best} clicks from Home`);
  }

  // By the menus it's four (Settings, Access control: T046), by Go to it's two.
  await home();
  await click(/^Go to/);
  await b.waitFor(`!!document.querySelector(".quick-input")`);
  await b.fill(".quick-input", `web access ${name}`);
  await b.waitFor(`document.querySelectorAll(".quick-item").length === 1`);
  await b.eval(`document.querySelector(".quick-item").click()`);
  clicks++;
  await b.waitFor(`/\\/apps\\/web\\/access$/.test(location.pathname) && /Access control/.test(document.querySelector("main").innerText)`);
  check("criterion 23: who has access to an app, by Go to", clicks <= 3, `${clicks} clicks from Home`);

  // J10, then J6: what was decided about it.
  await home();
  await click(new RegExp(`^${name}`), "main");
  await menu("Settings");
  await click(/^Delete( this)? project/, "main");
  await b.waitFor(`!!document.querySelector("#confirm-name")`, 30000);
  check("J10: it lists what goes, and asks for the name", /can't be undone/.test(await main()) && (await b.eval(`[...document.querySelectorAll("[role=dialog] button, dialog button")].some((e) => /^Delete/.test(e.innerText) && e.disabled)`)));
  await shot("delete");
  await b.fill("#confirm-name", name);
  await click(/^Delete/);
  await b.waitFor(`!document.querySelector("dialog[open], [role=dialog]")`, 60000);
  await sleep(1500);
  const after = await b.url();
  await shot("deleted");
  await b.waitFor(`fetch("/v1/projects/${project}", { headers: { "X-Serendip-Csrf": "1" } }).then((r) => r.status === 404)`, 120000);
  check("J10: the project is gone", true, new URL(after).pathname.replace(/[0-9a-f-]{36}/g, "…"));
  const left = ((await get("/v1/authorization/roleAssignments")).body ?? []).filter((r) => JSON.stringify(r).includes("t018-testers"));
  check("J10: so is the access given in it", left.length === 0, left.length ? `${left.length} left` : "");
  project = undefined;
  await menu("Approvals");
  await b.waitFor(`document.querySelector("main").innerText.includes(${J(name)})`, 15000).then(() => check("J6: the approvals name what was deleted", true), () => check("J6: the approvals name what was deleted", false));
  await shot("approvals");
  check("no page threw an error", errors.length === 0, errors.join(" | "));
} catch (e) {
  await shot("failed");
  check("the walk ran to its end", false, `${e.message.slice(0, 300)} at ${await b.url()}: ${(await main().catch(() => "")).slice(0, 500)} ${errors.join(" | ")}`);
} finally {
  // Only what this run made.
  if (project) console.log("deleted by the script:", await b.eval(`fetch("/v1/projects/${project}?cascade=true", { method: "DELETE", headers: { "X-Serendip-Csrf": "1" } }).then((r) => r.status)`).catch((e) => e.message));
  await b.close();
}
console.log(failed.length ? `FAILED: ${failed.join("; ")}` : "all passed");
process.exit(failed.length ? 1 : 0);
