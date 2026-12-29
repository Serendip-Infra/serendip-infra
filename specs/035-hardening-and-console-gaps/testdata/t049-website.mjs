// Spec 035 T049: a repository of web pages without a Dockerfile, made into a
// plain website from its failed build's own offer, opened at its address, and
// then given another home page. The Project it made is deleted again.
//   node t049-website.mjs <shotsDir> [--base=http://localhost:8088]
import { mkdirSync } from "node:fs";
import { request } from "node:http";
import { homedir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const dir = process.argv[2], base = process.argv.find((a) => a.startsWith("--base="))?.slice(7) ?? "http://localhost:8088";
const repository = "https://github.com/Yasindu007/WD-D_GP_Goal-14-Life-below-water";
const { launch, thunderLogin, sleep } = await import(pathToFileURL(process.env.CDP ?? join(homedir(), ".serendip-t018/cdp.mjs")).href);
mkdirSync(dir, { recursive: true });
const b = await launch({ width: 1366, height: 1000, port: 9400 + Math.floor(Math.random() * 20000) });
const api = async (method, path, body) => {
  const r = await b.eval(`fetch(${JSON.stringify(path)}, { method: "${method}", headers: { "X-Serendip-Csrf": "1", "Content-Type": "application/json" }${body ? `, body: ${JSON.stringify(JSON.stringify(body))}` : ""} }).then(async (r) => ({ status: r.status, body: await r.json().catch(() => null) }))`);
  if (r.status >= 300) throw new Error(`${method} ${path}: ${r.status} ${JSON.stringify(r.body)}`);
  return r.body;
};
const owned = (name, kind, id, spec) => ({ metadata: { name, ownerRefs: [{ kind, id }] }, spec });
// The address as a browser asks for it: *.localhost is this machine.
const get = (url, path) => new Promise((done) => {
  const u = new URL(path, url);
  request({ host: "127.0.0.1", port: u.port || 80, path: u.pathname, headers: { host: u.host }, timeout: 5000 }, (r) => {
    let t = "";
    r.on("data", (c) => (t += c)).on("end", () => done({ status: r.statusCode, type: r.headers["content-type"], title: /<title>(.*?)<\/title>/s.exec(t)?.[1]?.trim(), text: t }));
  }).on("error", (e) => done({ status: e.code })).end();
});
const t0 = Date.now(), at = () => ((Date.now() - t0) / 1000).toFixed(0) + " s";
const until = async (what, f, ms = 150_000) => {
  for (const end = Date.now() + ms; Date.now() < end; await sleep(700)) {
    const v = await f();
    if (v) return v;
  }
  throw new Error(`timed out: ${what}`);
};
const show = ({ text, ...r }) => JSON.stringify(r);
let project;
try {
  await b.goto(base + "/");
  if (!(await b.eval(`!!document.querySelector("input[type=password]")`))) await b.clickText("Sign in").catch(() => {});
  await thunderLogin(b);
  await b.waitFor(`!!document.querySelector("nav a[href='/projects']")`, 30000);
  project = (await api("POST", "/v1/projects", { metadata: { name: `t049-${Date.now().toString(36)}` }, spec: {} })).metadata.id;
  const env = (await api("POST", "/v1/environments", owned("development", "Project", project, {}))).metadata.id;
  const app = (await api("POST", "/v1/applications", owned("t049", "Project", project, {}))).metadata.id;
  const comp = (await api("POST", "/v1/components", owned("site", "Application", app, { image: "", source: { repository }, ports: [{ name: "http", port: 3000, expose: true }] }))).metadata.id;
  const dep = (await api("POST", "/v1/deployments", owned("site", "Environment", env, { component: comp }))).metadata.id;
  const builds = () => api("GET", `/v1/components/${comp}/builds`);
  const ended = (n) => until(`build ${n}`, async () => { const all = await builds(); return all.length >= n && ["Succeeded", "Failed"].includes(all[0].status.phase) && all[0]; });
  const first = await ended(1);
  console.log(at(), "build 1:", first.status.phase);
  await b.goto(`${base}/projects/${project}/applications/${app}/components/${comp}/builds/${first.metadata.id}`);
  await b.waitFor(`!!document.querySelector("#build-page")`, 20000);
  console.log(at(), "offer:", await b.eval(`document.querySelector("section[aria-label=Result]")?.innerText.replace(/\\s+/g, " ").slice(0, 300)`), "| chosen:", await b.eval(`document.querySelector("#build-page").value`));
  await b.shot(join(dir, "offer.png"));
  await b.clickText("Build as a website");
  const second = await ended(2);
  console.log(at(), "build 2:", second.status.phase, second.status.image);
  if (second.status.phase !== "Succeeded") throw new Error("the website didn't build");
  const spec = (await api("GET", `/v1/components/${comp}`)).spec;
  console.log("spec:", JSON.stringify({ source: spec.source, ports: spec.ports }));
  const url = await until("an address", async () => /"url":"(http[^"]+)"/.exec(JSON.stringify((await api("GET", `/v1/deployments/${dep}`)).status))?.[1]);
  const home = await until("the site at its address", async () => { const r = await get(url, "/"); return r.status === 200 && r; });
  console.log(at(), url, show(home));
  for (const p of ["/home.html", "/CSS/Home.css", "/.git/config"]) console.log(" ", p, show(await get(url, p)));
  await b.goto(`${base}/projects/${project}/applications/${app}/components/${comp}/builds/${second.metadata.id}`);
  await sleep(2500);
  await b.shot(join(dir, "built.png"));
  await b.goto(url);
  await sleep(1500);
  await b.shot(join(dir, "site.png"));
  await b.goto(base + "/");
  const now = await api("GET", `/v1/components/${comp}`);
  await api("PUT", `/v1/components/${comp}`, { metadata: now.metadata, spec: { ...now.spec, source: { ...now.spec.source, homePage: "splash.html" } } });
  const third = await ended(3);
  console.log(at(), "build 3:", third.status.phase, third.status.image, "same commit:", third.status.commit === second.status.commit);
  const other = await until("the other home page", async () => { const r = await get(url, "/"); return r.status === 200 && r.text !== home.text && r; });
  console.log(at(), "rolled out:", show(other), "is splash.html:", other.text === (await get(url, "/splash.html")).text);
} catch (e) {
  console.log("ERR", e.message);
  process.exitCode = 1;
} finally {
  // Only the Project this run made.
  if (project) console.log("deleted:", await b.eval(`fetch("/v1/projects/${project}?cascade=true", { method: "DELETE", headers: { "X-Serendip-Csrf": "1" } }).then((r) => r.status)`).catch((e) => e.message));
  await b.close();
}
