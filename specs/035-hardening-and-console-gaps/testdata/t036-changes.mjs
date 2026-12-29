// Spec 035 T036's follow-up, by clicks: an expense changed, a secret renamed,
// a template edited, each as an Owner. It signs in with an API key, so run it
// on a throwaway serendipd with an empty store, never one in use:
//   SERENDIP_DB_PATH=t.db SERENDIP_ADDR=127.0.0.1:18436 SERENDIP_API_KEYS=<key>:tester serendipd
//   KEY=<key> node t036-changes.mjs <shotsDir> [--base=http://127.0.0.1:18436]
// Such a server has no secrets store, so the secret's rename runs on the dev
// server instead, signed in, in a Project it makes and deletes again:
//   node t036-changes.mjs <shotsDir> --secret --base=http://localhost:8088 --dist=<built console>
import { existsSync, mkdirSync, readFileSync } from "node:fs";
import { homedir } from "node:os";
import { extname, join } from "node:path";
import { pathToFileURL } from "node:url";

const dir = process.argv[2], arg = (n) => process.argv.find((a) => a.startsWith(`--${n}=`))?.slice(n.length + 3);
const base = arg("base") ?? "http://127.0.0.1:18436", key = process.env.KEY, onlySecret = process.argv.includes("--secret"), dist = arg("dist");
const { launch, thunderLogin, sleep } = await import(pathToFileURL(process.env.CDP ?? join(homedir(), ".serendip-t018/cdp.mjs")).href);
mkdirSync(dir, { recursive: true });
const wrong = [], check = (ok, what) => { console.log(ok ? "ok  " : "FAIL", what); if (!ok) wrong.push(what); };
const api = async (method, path, body) => {
  const init = { method, headers: { ...(key ? { Authorization: `Bearer ${key}` } : { "X-Serendip-Csrf": "1" }), "Content-Type": "application/json" }, ...(body ? { body: JSON.stringify(body) } : {}) };
  const r = await b.eval(`fetch(${JSON.stringify(path)}, ${JSON.stringify(init)}).then(async (r) => ({ status: r.status, body: await r.json().catch(() => null) }))`);
  if (r.status >= 300) throw new Error(`${method} ${path}: ${r.status} ${JSON.stringify(r.body)}`);
  return r.body;
};
const b = await launch({ width: 1366, height: 1000, port: 9400 + Math.floor(Math.random() * 20000) });
const errors = [];
b.on((m) => { if (m.method === "Runtime.exceptionThrown") errors.push(m.params.exceptionDetails.exception?.description?.split("\n")[0]); });
const inDialog = (text) => b.clickText(text, "dialog[open] button");
const closed = () => b.waitFor(`!document.querySelector("dialog[open]")`, 15000);
const more = async (label, item) => {
  await b.waitFor(`!!document.querySelector('button[aria-label=${JSON.stringify(label)}]')`, 15000);
  await b.eval(`document.querySelector('button[aria-label=${JSON.stringify(label)}]').click()`);
  await b.waitFor(`[...document.querySelectorAll("[role=menuitem]")].some((x) => x.innerText.startsWith(${JSON.stringify(item)}) && !x.getAttribute("aria-disabled"))`, 15000);
  await b.clickText(item, "[role=menuitem]");
  await b.waitFor(`!!document.querySelector("dialog[open]")`, 15000);
};
const shots = async (name) => {
  await b.shot(join(dir, name + ".png"));
  await b.send("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
  await sleep(300);
  check(await b.eval(`document.documentElement.scrollWidth <= 390 && [...document.querySelectorAll("dialog[open]")].every((d) => d.scrollWidth <= d.clientWidth)`), `${name}: nothing sideways at 390 px`);
  await b.send("Emulation.clearDeviceMetricsOverride");
};

let project;
async function secretRenamed() {
  if (dist) {
    const csp = (await fetch(base + "/")).headers.get("content-security-policy");
    const types = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".woff2": "font/woff2", ".svg": "image/svg+xml" };
    b.on((m) => {
      if (m.method !== "Fetch.requestPaused") return;
      const { requestId, request } = m.params, u = new URL(request.url), asset = extname(u.pathname) !== "", file = join(dist, u.pathname);
      if (u.origin !== base || /^\/(v1|auth)(\/|$)/.test(u.pathname) || (asset && !existsSync(file))) return void b.send("Fetch.continueRequest", { requestId });
      const from = asset ? file : join(dist, "index.html");
      b.send("Fetch.fulfillRequest", { requestId, responseCode: 200, responseHeaders: [{ name: "Content-Type", value: types[extname(from)] ?? "application/octet-stream" }, { name: "Content-Security-Policy", value: csp }], body: readFileSync(from).toString("base64") });
    });
    await b.send("Fetch.enable", { patterns: [{ urlPattern: base + "/*" }] });
  }
  await b.goto(base + "/");
  if (!(await b.eval(`!!document.querySelector("input[type=password]")`))) await b.clickText("Sign in").catch(() => {});
  await thunderLogin(b);
  await b.waitFor(`!!document.querySelector("nav a[href='/projects']")`, 30000);
  project = (await api("POST", "/v1/projects", { metadata: { name: "shop" }, spec: {} })).metadata.id;
  const secret = (name) => api("POST", "/v1/secrets", { metadata: { name, ownerRefs: [{ kind: "Project", id: project }] }, spec: { path: name } });
  const db = (await secret("db")).metadata.id;
  await secret("mail");
  await b.goto(`${base}/projects/${project}/secrets/${db}`);
  await more("More", "Rename secret");
  await b.fill("#rename-secret", "mail");
  await inDialog("Save name");
  await b.waitText("There's already a secret of this name here.", 15000);
  await shots("secret-rename");
  await b.fill("#rename-secret", "database");
  await inDialog("Save name");
  await closed();
  await b.waitFor(`document.querySelector("main h1")?.innerText === "database"`, 15000);
  const s = await api("GET", `/v1/secrets/${db}`);
  check(s.metadata.name === "database" && s.spec.path === "db", "a taken name is refused; another is saved and shown, and the path stays");

}
async function expenseAndTemplate() {
  await b.send("Network.setExtraHTTPHeaders", { headers: { Authorization: `Bearer ${key}` } });
  await b.goto(base + "/");

  const day = (n) => new Date(Date.now() + n * 86_400_000).toISOString().slice(0, 10);
  const uid = "0b7c2d1e-0000-4000-8000-000000000001";
  const spec = { type: "recurring", category: "internet", amount: 30, from: day(-40), nodeLinks: [{ nodeName: "attic", nodeUID: uid, from: day(-40) }] };
  const expense = (await api("POST", "/v1/expenses", { metadata: { name: "internet" }, spec })).metadata.id;
  const template = (await api("POST", "/v1/templates", { metadata: { name: "web-app" }, spec: { displayName: "Web app" } })).metadata.id;

  await b.goto(base + "/costs?tab=expenses");
  await more("More for internet", "Change expense");
  await b.fill("#exp-amount", "35");
  await b.eval(`(() => { const e = document.querySelector("#exp-node"); Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value").set.call(e, ""); e.dispatchEvent(new Event("change", { bubbles: true })); })()`);
  await shots("expense-change");
  await inDialog("Save expense");
  await closed();
  const x = (await api("GET", `/v1/expenses/${expense}`)).spec;
  check(x.amount === 35 && x.from === day(-40), "the amount is changed, and nothing else of it");
  check(x.nodeLinks.length === 1 && x.nodeLinks[0].until === day(0), "its machine is left from today, and the past stays the machine's");
  await shots("expenses");

  await b.goto(`${base}/templates/${template}`);
  await more("More", "Edit template");
  await b.fill("#template-name", "site");
  await b.fill("#template-title", "Website");
  await b.fill("#template-description", "One web app.");
  await shots("template-edit");
  await inDialog("Save template");
  await closed();
  await b.waitText("One web app.", 15000);
  const t = await api("GET", `/v1/templates/${template}`);
  check(t.metadata.name === "site" && t.spec.displayName === "Website", "the template's name, title and description are changed");
}

try {
  await (onlySecret ? secretRenamed() : expenseAndTemplate());
  check(errors.length === 0, `no errors in the browser${errors.length ? ": " + errors.join(" | ") : ""}`);
} catch (e) {
  wrong.push(e.message);
  console.log("ERR ", e.message);
  await b.shot(join(dir, "error.png")).catch(() => {});
} finally {
  // Only the Project this run made.
  if (project) await api("DELETE", `/v1/projects/${project}?cascade=true`).then(() => console.log("deleted the project"), (e) => (wrong.push(e.message), console.log("ERR ", e.message)));
  await b.close();
}
console.log(wrong.length ? `${wrong.length} wrong` : "all good");
process.exit(wrong.length ? 1 : 0);
