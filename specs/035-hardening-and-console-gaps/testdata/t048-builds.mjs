// Spec 035 T048: two real builds on a dev cluster, watched on their own pages:
// a small sample, whose log must go through its four stages live, and a
// repository without a Dockerfile, which must say so. Then the Project it made
// is deleted again.
//   node t048-builds.mjs <shotsDir> [--base=http://localhost:8088]
import { mkdirSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const dir = process.argv[2], base = process.argv.find((a) => a.startsWith("--base="))?.slice(7) ?? "http://localhost:8088";
const good = { repository: "https://github.com/openriti-platform/sample-workloads", path: "project-url-shortener/redis" };
const none = { repository: "https://github.com/Yasindu007/WD-D_GP_Goal-14-Life-below-water" };
const { launch, thunderLogin, sleep } = await import(pathToFileURL(process.env.CDP ?? join(homedir(), ".serendip-t018/cdp.mjs")).href);
mkdirSync(dir, { recursive: true });
const b = await launch({ width: 1366, height: 1000, port: 9400 + Math.floor(Math.random() * 20000) });
const api = async (method, path, body) => {
  const r = await b.eval(`fetch(${JSON.stringify(path)}, { method: "${method}", headers: { "X-Serendip-Csrf": "1", "Content-Type": "application/json" }${body ? `, body: ${JSON.stringify(JSON.stringify(body))}` : ""} }).then(async (r) => ({ status: r.status, body: await r.json().catch(() => null) }))`);
  if (r.status >= 300) throw new Error(`${method} ${path}: ${r.status} ${JSON.stringify(r.body)}`);
  return r.body;
};
const owned = (name, kind, id, spec) => ({ metadata: { name, ownerRefs: [{ kind, id }] }, spec });
const stages = `[...document.querySelectorAll(".stage-head")].map((e) => e.innerText.replace(/\\s+/g, " ")).join(" | ")`;
let project;
try {
  await b.goto(base + "/");
  if (!(await b.eval(`!!document.querySelector("input[type=password]")`))) await b.clickText("Sign in").catch(() => {});
  await thunderLogin(b);
  await b.waitFor(`!!document.querySelector("nav a[href='/projects']")`, 30000);
  project = (await api("POST", "/v1/projects", { metadata: { name: `t048-${Date.now().toString(36)}` }, spec: {} })).metadata.id;
  const env = (await api("POST", "/v1/environments", owned("development", "Project", project, {}))).metadata.id;
  const app = (await api("POST", "/v1/applications", owned("t048", "Project", project, {}))).metadata.id;
  const made = {};
  for (const [name, source] of Object.entries({ good, none })) {
    made[name] = (await api("POST", "/v1/components", owned(name, "Application", app, { image: "", source, ports: [{ name: "tcp", port: 6379 }] }))).metadata.id;
    await api("POST", "/v1/deployments", owned(name, "Environment", env, { component: made[name] }));
  }
  const t0 = Date.now();
  for (const name of ["good", "none"]) {
    let build;
    while (!(build = (await api("GET", `/v1/components/${made[name]}/builds`))[0])) await sleep(500);
    await b.goto(`${base}/projects/${project}/applications/${app}/components/${made[name]}/builds/${build.metadata.id}`);
    let said = "", shot = 0;
    while (Date.now() - t0 < 270_000) {
      const now = await b.eval(stages).catch(() => "");
      const plain = now.replace(/\d+ min |\d+ s /g, "");
      if (now && plain !== said) {
        console.log(name, ((Date.now() - t0) / 1000).toFixed(0) + " s:", now);
        said = plain;
        await b.shot(join(dir, `${name}-${++shot}.png`));
      }
      if (/Failed|Deploy (Done|Failed)/.test(now)) break;
      await sleep(400);
    }
    await sleep(1500);
    console.log(name, "notice:", await b.eval(`document.querySelector("section[aria-label=Result]")?.innerText.replace(/\\s+/g, " ").slice(0, 260)`));
    await b.shot(join(dir, `${name}-end.png`));
  }
} catch (e) {
  console.log("ERR", e.message);
  process.exitCode = 1;
} finally {
  // Only the Project this run made.
  if (project) console.log("deleted:", await b.eval(`fetch("/v1/projects/${project}?cascade=true", { method: "DELETE", headers: { "X-Serendip-Csrf": "1" } }).then((r) => r.status)`).catch((e) => e.message));
  await b.close();
}
