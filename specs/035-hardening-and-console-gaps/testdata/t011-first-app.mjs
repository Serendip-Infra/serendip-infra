// Spec 035 T011: journey 1 for real, on a dev cluster: a new Project and its
// first app through the console's own forms, timed until the app's address
// answers (with nginx's own page), then everything it made is deleted again.
//   node t011-first-app.mjs --dist=<built console> [--base=http://localhost:8088] [--image=nginx:1.27-alpine] [--port=80] [--shots=<dir>] [--width=1366]
// The browser gets the build's files under the server's address, as pages.mjs
// does. A server older than GET /v1/projects/{id}/overview has that one answer
// put together from its own lists.
import { existsSync, mkdirSync, readFileSync } from "node:fs";
import { homedir } from "node:os";
import { extname, join } from "node:path";
import { pathToFileURL } from "node:url";

const opt = Object.fromEntries(process.argv.slice(2).map((a) => { const [k, ...v] = a.slice(2).split("="); return [k, v.join("=")]; }));
const base = opt.base ?? "http://localhost:8088", image = opt.image ?? "nginx:1.27-alpine", port = opt.port ?? "80";
const name = `t011-${Date.now().toString(36)}`;
const { launch, thunderLogin, sleep } = await import(pathToFileURL(process.env.CDP ?? join(homedir(), ".serendip-t018/cdp.mjs")).href);
if (opt.shots) mkdirSync(opt.shots, { recursive: true });
const b = await launch({ width: Number(opt.width ?? 1366), height: 768, port: 9400 + Math.floor(Math.random() * 20000) });
const shot = (n) => (opt.shots ? b.shot(join(opt.shots, `${n}.png`)) : undefined);
const csp = (await fetch(base + "/")).headers.get("content-security-policy");
const types = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".woff2": "font/woff2", ".svg": "image/svg+xml" };
const errors = [];
let overview = "";
b.on((m) => {
  if (m.method === "Runtime.exceptionThrown") errors.push(m.params.exceptionDetails.exception?.description?.split("\n")[0] ?? m.params.exceptionDetails.text);
  if (m.method !== "Fetch.requestPaused") return;
  const { requestId, request } = m.params, u = new URL(request.url), file = join(opt.dist, u.pathname), asset = extname(u.pathname) !== "";
  const id = /^\/v1\/projects\/([^/]+)\/overview$/.exec(u.pathname)?.[1];
  if (id && overview === "made")
    return void b.eval(`(${overviewFrom})(${JSON.stringify(id)})`).then((o) => b.send("Fetch.fulfillRequest", { requestId, responseCode: 200, responseHeaders: [{ name: "Content-Type", value: "application/json" }], body: Buffer.from(JSON.stringify(o)).toString("base64") }));
  if (u.origin !== base || /^\/(v1|auth)(\/|$)/.test(u.pathname) || (asset && !existsSync(file))) return void b.send("Fetch.continueRequest", { requestId });
  const from = asset ? file : join(opt.dist, "index.html");
  b.send("Fetch.fulfillRequest", { requestId, responseCode: 200, responseHeaders: [{ name: "Content-Type", value: types[extname(from)] ?? "application/octet-stream" }, { name: "Content-Security-Policy", value: csp }], body: readFileSync(from).toString("base64") });
});
/** Runs in the page. */
async function overviewFrom(id) {
  const g = async (p) => (await (await fetch(p, { headers: { "X-Serendip-Csrf": "1" } })).json()) ?? [];
  const own = (x, k) => x.metadata.ownerRefs?.find((o) => o.kind === k)?.id;
  const [p, envs, apps, comps, deps] = await Promise.all([g(`/v1/projects/${id}`), g(`/v1/environments?ownerId=${id}`), g(`/v1/applications?ownerId=${id}`), g("/v1/components"), g("/v1/deployments")]);
  const last = new Set((p.spec.pipeline?.paths ?? []).flatMap((x) => x.to)), mine = comps.filter((c) => apps.some((a) => a.metadata.id === own(c, "Application")));
  const named = (x) => ({ id: x.metadata.id, name: x.metadata.name });
  return { ...named(p), environments: envs.sort((x, y) => last.has(x.metadata.id) - last.has(y.metadata.id)).map(named), applications: apps.map(named), components: mine.map((c) => ({ ...named(c), application: own(c, "Application") })),
    deployments: deps.filter((d) => mine.some((c) => c.metadata.id === d.spec.component)).map((d) => ({ ...named(d), component: d.spec.component, environment: own(d, "Environment"), release: d.status.release || undefined, endpoints: d.status.endpoints, ready: d.status.conditions?.find((c) => c.type === "Ready") ?? null })),
    attention: { firingAlerts: 0, openIncidents: 0, alerts: [], incidents: [] } };
}
const button = (t) => b.waitFor(`(() => { const x = [...document.querySelectorAll("main button")].find((e) => e.innerText.trim() === ${JSON.stringify(t)} && !e.disabled); x?.click(); return !!x; })()`, 15000);
const steps = `[...document.querySelectorAll("ol[aria-label='Getting it running'] li")].map((e) => e.innerText.replace(/\\s+/g, " ")).join(", ")`;
let project;
try {
  await b.send("Fetch.enable", { patterns: [{ urlPattern: base + "/*" }] });
  await b.goto(base + "/");
  if (!(await b.eval(`!!document.querySelector("input[type=password]")`))) await b.clickText("Sign in").catch(() => {});
  await thunderLogin(b);
  await b.waitFor(`!!document.querySelector("nav a[href='/projects']")`, 30000);
  const get = (p) => b.eval(`fetch(${JSON.stringify(p)}, { headers: { "X-Serendip-Csrf": "1" } }).then(async (r) => ({ status: r.status, body: await r.json().catch(() => null) }))`);
  const known = (await get("/v1/projects")).body?.[0]?.metadata.id;
  overview = known && (await get(`/v1/projects/${known}/overview`)).status === 200 ? "served" : "made";
  const t0 = Date.now(), at = () => ((Date.now() - t0) / 1000).toFixed(1) + " s", log = {};
  await b.eval(`(history.pushState(null, "", "/projects/new"), dispatchEvent(new PopStateEvent("popstate")))`);
  await b.waitFor(`!!document.querySelector("#project-name")`, 15000);
  await b.fill("#project-name", name);
  await button("Create project");
  await b.waitFor(`location.pathname.endsWith("/applications/new")`, 30000);
  project = (await b.url()).split("/projects/")[1].split("/")[0];
  await b.waitFor(`!!document.querySelector("#comp-name")`, 30000);
  log.project = at();
  await b.fill("#comp-name", "web");
  await b.fill("#comp-image", image);
  await b.fill("#app-port", port);
  await shot("1-form");
  await button("Create and deploy");
  await b.waitFor(`location.pathname.includes("/components/") && ${steps} !== ""`, 30000);
  log.created = at();
  log.first = await b.eval(steps);
  await shot("2-progress");
  await b.waitFor(`document.querySelector("main").innerText.includes("web is running.")`, 290000);
  log.running = at();
  log.last = await b.eval(steps);
  await shot("3-running");
  const address = await b.eval(`[...document.querySelectorAll("main a")].find((a) => a.innerText.trim() === "Open app")?.href ?? ""`);
  // As a person would: the browser opens it. (Node can't look up *.localhost.)
  let seen = "";
  await b.send("Fetch.disable");
  for (let i = 0; i < 40 && !seen.includes("nginx"); i++) { await b.goto(address); seen = await b.eval("document.title + ' ' + (document.body?.innerText ?? '').slice(0, 80)").catch(() => ""); }
  log.address = address;
  log.answered = `${at()}: ${seen.replace(/\s+/g, " ")}`;
  await shot("4-open");
  await b.goto(base + "/projects");
  await b.waitFor(`!!document.querySelector("nav a[href='/projects']")`, 30000);
  console.log(JSON.stringify({ overview, image, ...log, errors }, null, 1));
  if (!seen.includes("nginx")) process.exitCode = 1;
} catch (e) {
  await shot("failed");
  console.log("ERR", e.message, await b.eval(`document.querySelector("main")?.innerText.slice(0, 600)`).catch(() => ""), errors);
  process.exitCode = 1;
} finally {
  // Only what was made here: the Project with this run's own name.
  project ??= (await b.eval(`fetch("/v1/projects", { headers: { "X-Serendip-Csrf": "1" } }).then((r) => r.json()).then((l) => l.find((p) => p.metadata.name === ${JSON.stringify(name)})?.metadata.id)`).catch(() => undefined)) ?? undefined;
  if (project) console.log("deleted:", await b.eval(`fetch("/v1/projects/${project}?cascade=true", { method: "DELETE", headers: { "X-Serendip-Csrf": "1" } }).then((r) => r.status)`).catch((e) => e.message));
  await b.close();
}
