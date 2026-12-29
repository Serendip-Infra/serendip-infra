// Spec 035 T034, journey J5 by clicks on a running server: an Owner is told
// which role sets a value; with it, a secret variable is given a value of several
// lines on the app's Variables page, then replaced from the secret's page and from
// there. Its eye shows it after the password again (T054). A plain one gets
// another value in one environment (T053), and removing the secret one offers
// to delete its secret (T055). Every request the browser sends is recorded:
// only the eye's reads a value, and the typed one is only in the three that
// store it (criterion 20). The Project it made is deleted again.
//   node t034-secrets.mjs <shotsDir> [--base=http://localhost:8088] [--dist=<built console>]
import { existsSync, mkdirSync, readFileSync } from "node:fs";
import { homedir } from "node:os";
import { extname, join } from "node:path";
import { pathToFileURL } from "node:url";

const dir = process.argv[2], arg = (n) => process.argv.find((a) => a.startsWith(`--${n}=`))?.slice(n.length + 3);
const base = arg("base") ?? "http://localhost:8088", dist = arg("dist");
const { launch, thunderLogin, sleep } = await import(pathToFileURL(process.env.CDP ?? join(homedir(), ".serendip-t018/cdp.mjs")).href);
mkdirSync(dir, { recursive: true });
const b = await launch({ width: 1366, height: 1000, port: 9400 + Math.floor(Math.random() * 20000) });
const wrong = [], check = (ok, what) => { console.log(ok ? "ok  " : "FAIL", what); if (!ok) wrong.push(what); };
const mark = "t034typed", first = `${mark}-one\n  ${mark}-two\n`, second = `${mark}-three`, third = `${mark}-four`;

let own = false; // the script's own calls aren't the console's
const sent = [], errors = [];
b.on((m) => {
  const p = m.params;
  if (m.method === "Network.requestWillBeSent" && !own) sent.push({ method: p.request.method, url: p.request.url, body: p.request.postData ?? "" });
  if (m.method === "Runtime.exceptionThrown") errors.push(p.exceptionDetails.exception?.description?.split("\n")[0] ?? p.exceptionDetails.text);
  if (m.method === "Runtime.consoleAPICalled" && p.type === "error") errors.push(p.args.map((a) => a.value ?? a.description).join(" ").slice(0, 200));
});
const api = async (method, path, body) => {
  own = true;
  const r = await b.eval(`fetch(${JSON.stringify(path)}, { method: "${method}", headers: { "X-Serendip-Csrf": "1", "Content-Type": "application/json" }${body ? `, body: ${JSON.stringify(JSON.stringify(body))}` : ""} }).then(async (r) => ({ status: r.status, body: await r.json().catch(() => null) }))`);
  await sleep(50);
  own = false;
  if (r.status >= 300) throw new Error(`${method} ${path}: ${r.status} ${JSON.stringify(r.body)}`);
  return r.body;
};
const owned = (name, kind, id, spec) => ({ metadata: { name, ownerRefs: [{ kind, id }] }, spec });
const field = (label) => `[...document.querySelectorAll("dialog[open] label")].find((l) => l.innerText.trim() === ${JSON.stringify(label)})`;
const fill = async (label, value) => b.fill("#" + (await b.eval(`${field(label)}.htmlFor`)), value);
const inDialog = (text) => b.clickText(text, "dialog[open] button");
const enabled = (text) => b.waitFor(`[...document.querySelectorAll("main button")].some((x) => x.innerText.trim() === ${JSON.stringify(text)} && !x.disabled)`, 15000);
const shots = async (name) => {
  await b.shot(join(dir, name + ".png"));
  await b.send("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
  await sleep(300);
  check(await b.eval(`document.documentElement.scrollWidth <= 390 && [...document.querySelectorAll("dialog[open]")].every((d) => d.scrollWidth <= d.clientWidth)`), `${name}: nothing sideways at 390 px`);
  await b.shot(join(dir, name + "-390.png"));
  await b.send("Emulation.clearDeviceMetricsOverride");
};
/** The page holds the typed value nowhere: text, markup, address, history, storage. */
const clean = (typing) => b.eval(`(() => { const m = ${JSON.stringify(mark)}, at = [];
  if (document.documentElement.outerHTML.includes(m) && !${typing}) at.push("markup");
  if ([...document.querySelectorAll("pre")].some((p) => p.textContent.includes(m))) at.push("request shown");
  if (location.href.includes(m) || JSON.stringify(history.state ?? "").includes(m)) at.push("address");
  if (JSON.stringify({ ...localStorage }).includes(m) || JSON.stringify({ ...sessionStorage }).includes(m)) at.push("storage");
  return at.join(", "); })()`);
const stays = async (when, typing = false) => { const at = await clean(typing); check(at === "", `${when}: the typed value is nowhere else${at && ": " + at}`); };

let project;
try {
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
  const { actor } = await api("GET", "/v1/session");
  project = (await api("POST", "/v1/projects", { metadata: { name: `t034-${Date.now().toString(36)}` }, spec: {} })).metadata.id;
  await api("POST", "/v1/environments", owned("development", "Project", project, {}));
  const app = (await api("POST", "/v1/applications", owned("t034", "Project", project, {}))).metadata.id;
  const comp = (await api("POST", "/v1/components", owned("web", "Application", app, { image: "nginx:1.27", ports: [{ name: "http", port: 80 }] }))).metadata.id;

  const may = async () => (await api("GET", `/v1/authorization/permissions?scope=Project/${project}`)).permissions.some((p) => (p.dataActions ?? []).length > 0);
  if (await may()) console.log("--   this person may set values already, so the Owner's view isn't tried");
  else {
    await b.goto(`${base}/projects/${project}/secrets`);
    await enabled("New secret");
    await b.clickText("New secret");
    check(await b.eval(`!${field("Value")} && document.querySelector("dialog[open]").innerText.includes("Only a Secrets Officer")`), "an Owner is told which role sets a value, and gets no field for it");
    await shots("owner");
    const role = (await api("GET", "/v1/authorization/roleDefinitions")).find((r) => r.spec.roleName === "Secrets Officer").metadata.id;
    await api("POST", "/v1/authorization/roleAssignments", { metadata: { name: "t034" }, spec: { principal: { type: "person", id: actor.replace(/^person:/, "") }, roleDefinitionId: role, scope: { kind: "Project", id: project } } });
  }

  const env = (await api("GET", `/v1/environments?ownerId=${project}`))[0].metadata.id;
  const dep = (await api("POST", "/v1/deployments", owned("web", "Environment", env, { component: comp }))).metadata.id;
  const page = `${base}/projects/${project}/applications/${app}/components/${comp}/variables`;
  const closed = () => b.waitFor(`!document.querySelector("dialog[open]")`, 15000);
  const more = async (of, item) => {
    await b.waitFor(`!!document.querySelector('[aria-label="More for ${of}"]')`, 15000);
    await b.eval(`document.querySelector('[aria-label="More for ${of}"]').click()`);
    await b.waitFor(`[...document.querySelectorAll("[role=menuitem]")].some((x) => x.innerText.trim() === ${JSON.stringify(item)})`, 15000);
    await b.clickText(item, "[role=menuitem]");
    await b.waitFor(`!!document.querySelector("dialog[open] ${item === "Remove" ? "button" : "textarea"}")`, 15000);
  };
  await b.goto(page);
  await enabled("Add variable");
  await b.clickText("Add variable");
  await b.waitFor(`!!${field("Value")}`, 15000);
  await fill("Name", "DB_PASSWORD");
  await b.waitFor(`!document.querySelector("dialog[open] input[type=checkbox]").disabled`, 15000);
  await b.eval(`document.querySelector("dialog[open] input[type=checkbox]").click()`);
  await fill("Value", first);
  check((await b.eval(`getComputedStyle(document.querySelector("dialog[open] textarea")).webkitTextSecurity`)) === "disc", "what's typed shows as dots");
  await stays("while typing", true);
  await shots("form");
  await inDialog("Save");
  await closed();
  const secret = (await api("GET", "/v1/secrets")).find((s) => s.metadata.ownerRefs?.some((o) => o.id === project))?.metadata.id;
  await b.waitFor(`document.querySelector("main ul.variables")?.innerText.includes("DB_PASSWORD")`, 15000);
  check(true, "the variable is listed, with the secret made behind it");
  await stays("after adding");
  await shots("listed");
  check(JSON.stringify((await api("GET", `/v1/components/${comp}`)).spec.secretEnv) === JSON.stringify([{ env: "DB_PASSWORD", secret, key: "value" }]), "the app names it");
  const value = `/v1/secrets/${secret}/value`;
  const refused = await api("GET", value).then(() => "", (e) => e.message);
  check(refused.includes("403") && refused.includes("confirm-sign-in") && !refused.includes(mark), "being signed in isn't enough to read it");
  const eye = (word) => `document.querySelector('[aria-label="${word} the value of DB_PASSWORD"]')`;
  await b.waitFor(`!!${eye("Show")}`, 15000);
  await b.eval(`${eye("Show")}.click()`);
  await b.waitFor(`document.body.innerText.includes("Enter your password again")`, 30000);
  await b.shot(join(dir, "password-again.png"));
  await thunderLogin(b);
  await b.waitFor(`!!${eye("Hide")}`, 30000);
  check((await b.eval(`${eye("Hide")}.parentElement.querySelector(".mono").textContent`)) === first, "the eye shows it after the password");
  check((await b.eval(`location.pathname`)).endsWith("/variables") && !(await b.eval(`location.href + JSON.stringify({ ...sessionStorage, ...localStorage })`)).includes(mark), "back on the same page, with the value in no address or storage");
  await shots("shown");
  await b.eval(`${eye("Hide")}.click()`);
  await stays("after hiding");
  check(JSON.stringify((await api("GET", `/v1/secrets/${secret}/value`)).data) === JSON.stringify({ value: first }), "the store has it exactly as typed, line breaks and spaces too");

  await b.goto(`${base}/projects/${project}/secrets/${secret}`);
  await enabled("Replace value");
  await shots("secret");
  await b.clickText("Replace value");
  check((await b.eval(`document.getElementById(${field("Key")}.htmlFor).value`)) === "value", "replacing starts with the key the app asks for");
  await fill("Value", second);
  await shots("replace");
  await inDialog("Replace value");
  await b.waitFor(`!document.querySelector("dialog[open]")`, 15000);
  await stays("after replacing");
  check(JSON.stringify((await api("GET", `/v1/secrets/${secret}/value`)).data) === JSON.stringify({ value: second }), "the store has the new value");

  await b.goto(page);
  await more("DB_PASSWORD", "Replace value");
  await b.waitFor(`!!${field("Value")}`, 15000);
  await fill("Value", third);
  await inDialog("Replace value");
  await b.waitFor(`!document.querySelector("dialog[open]")`, 15000);
  await stays("after replacing on the Variables page");
  check(JSON.stringify((await api("GET", `/v1/secrets/${secret}/value`)).data) === JSON.stringify({ value: third }), "and the one set from the Variables page");

  await b.clickText("Add variable");
  await b.waitFor(`!!${field("Value")}`, 15000);
  await fill("Name", "LOG_LEVEL");
  await fill("Value", "info");
  await inDialog("Save");
  await closed();
  await more("LOG_LEVEL", "Different value in one environment");
  await fill("Value", "debug");
  await inDialog("Save");
  await closed();
  await sleep(500);
  const spec = (await api("GET", `/v1/components/${comp}`)).spec;
  check(spec.env.LOG_LEVEL === "info" && spec.secretEnv.length === 1 && spec.ports.length === 1, "a plain one is saved, and the rest of the app stays");
  check((await api("GET", `/v1/deployments/${dep}`)).spec.overrides.env.LOG_LEVEL === "debug", "development has its own value");
  check(await b.eval(`document.querySelector("main ul.variables").innerText.includes("Everywhere else")`), "the list says both");
  await shots("both");
  await more("LOG_LEVEL in development", "Remove");
  await inDialog("Remove");
  await closed();
  check(!(await api("GET", `/v1/deployments/${dep}`)).spec.overrides?.env, "and it's removed again");
  await more("DB_PASSWORD", "Remove");
  await inDialog("Remove");
  await b.waitFor(`[...document.querySelectorAll("dialog[open] button")].some((x) => x.innerText.trim() === "Delete secret" && !x.disabled)`, 15000);
  await shots("leftover");
  await inDialog("Delete secret");
  await closed();
  check(!(await api("GET", "/v1/secrets")).some((x) => x.metadata.id === secret), "removing the secret one deletes its secret, once asked");

  const holds = sent.filter((r) => r.url.includes(mark) || r.body.includes(mark)).map((r) => `${r.method} ${new URL(r.url).pathname}`);
  check(sent.length > 20, `${sent.length} requests of the console recorded`);
  check(sent.filter((r) => r.method === "GET" && /\/value(\?|$)/.test(r.url)).length === 2, "only the eye reads a value: refused, then after the password");
  check(holds.length === 3 && holds.every((r) => r === `POST /v1/secrets/${secret}/value`), "the typed value is in the three that store it only");
  check(errors.length === 0, `no errors in the browser${errors.length ? ": " + errors.join(" | ") : ""}`);
} catch (e) {
  wrong.push(e.message);
  console.log("ERR ", e.message);
  await b.shot(join(dir, "error.png")).catch(() => {});
} finally {
  // Only the Project this run made, and the role given on it.
  if (project) console.log("deleted:", await b.eval(`fetch("/v1/projects/${project}?cascade=true", { method: "DELETE", headers: { "X-Serendip-Csrf": "1" } }).then((r) => r.status)`).catch((e) => e.message));
  await b.close();
}
console.log(wrong.length ? `${wrong.length} wrong` : "all good");
process.exit(wrong.length ? 1 : 0);
