// Spec 035 T010: the log view with 5,000 lines on screen while more arrive.
// A small server gives the built console (../../../cmd/serendipd/console/dist/app)
// invented data, under the console's own security policy: 100 recent lines,
// then, once followed, 5,000 at once and RATE a second after. Headless Chrome
// follows for SECONDS, scrolls up and back, and records every long task.
//   node t010-logs.mjs [--rate=200] [--seconds=15] [--throttle=1] [--shot=<png>]
// --throttle=4 slows the browser's processor four times.
import { createServer } from "node:http";
import { existsSync, readFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, extname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const opt = Object.fromEntries(process.argv.slice(2).map((a) => a.slice(2).split("=")));
const rate = Number(opt.rate ?? 200), seconds = Number(opt.seconds ?? 15), throttle = Number(opt.throttle ?? 1);
const dist = join(dirname(fileURLToPath(import.meta.url)), "../../../cmd/serendipd/console/dist/app");
const csp = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'";
const at = "2026-12-26T10:00:00Z";
const meta = (id, name, kind, owner) => ({ id, name, kind, createdAt: at, updatedAt: at, resourceVersion: 1, ...(owner ? { ownerRefs: [{ kind: owner[0], id: owner[1] }] } : {}) });
const project = { metadata: meta("p1", "shop", "Project"), spec: { pipeline: { paths: [] } }, status: {} };
const app = { metadata: meta("a1", "storefront", "Application", ["Project", "p1"]), spec: {}, status: {} };
const comp = { metadata: meta("web", "web", "Component", ["Application", "a1"]), spec: { image: "nginx" }, status: {} };
const answers = {
  "/v1/session": { actor: "person:pat", method: "session" }, "/v1/readiness": {}, "/v1/projects": [project], "/v1/projects/p1": project, "/v1/applications/a1": app, "/v1/components/web": comp,
  "/v1/projects/p1/overview": { id: "p1", name: "shop", environments: [{ id: "dev", name: "development" }], applications: [{ id: "a1", name: "storefront" }], components: [{ id: "web", name: "web", application: "a1" }], deployments: [{ id: "d1", name: "web", component: "web", environment: "dev", ready: { type: "Ready", status: "True", reason: "Deployed", lastTransitionTime: at } }], attention: { firingAlerts: 0, openIncidents: 0, alerts: [], incidents: [] } },
};
let n = 0;
const words = "GET /cart 200 in 12 ms user=anonymous region=eu cache=miss trace=4f1c2a session started and finished without error ".repeat(3);
// Lengths vary, so some lines wrap: heights are measured, not assumed.
const line = () => ({ time: new Date().toISOString(), instance: "web-7d9f-x2k4q", line: `#${n} ${words.slice(0, 20 + ((n++ * 37) % 260))}` });
const server = createServer((req, res) => {
  const u = new URL(req.url, "http://x");
  if (u.pathname.startsWith("/v1/")) {
    if (u.pathname.startsWith("/v1/authorization/permissions")) return res.setHeader("Content-Type", "application/json").end(JSON.stringify({ permissions: [{ actions: ["*"], dataActions: ["*"] }] }));
    if (u.pathname.endsWith("/logs") && u.searchParams.get("follow")) {
      res.writeHead(200, { "Content-Type": "application/x-ndjson" });
      const send = (k) => res.write(Array.from({ length: k }, () => JSON.stringify(line()) + "\n").join(""));
      send(5000);
      const t = setInterval(() => send(Math.max(1, Math.round(rate / 20))), 50);
      return void req.on("close", () => clearInterval(t));
    }
    const body = u.pathname.endsWith("/logs") ? { lines: Array.from({ length: 100 }, line), truncated: false } : (answers[u.pathname] ?? []);
    return res.setHeader("Content-Type", "application/json").end(JSON.stringify(body));
  }
  const file = join(dist, u.pathname), asset = extname(u.pathname) !== "";
  if (asset && !existsSync(file)) return res.writeHead(404).end();
  const types = { ".js": "text/javascript", ".css": "text/css", ".woff2": "font/woff2", ".svg": "image/svg+xml" };
  res.writeHead(200, { "Content-Type": asset ? (types[extname(file)] ?? "application/octet-stream") : "text/html; charset=utf-8", "Content-Security-Policy": csp }).end(readFileSync(asset ? file : join(dist, "index.html")));
});
await new Promise((r) => server.listen(0, "127.0.0.1", r));
const { launch, sleep } = await import(pathToFileURL(process.env.CDP ?? join(homedir(), ".serendip-t018/cdp.mjs")).href);
const b = await launch({ width: 1366, height: 768, port: 9400 + (process.pid % 400) });
try {
  await b.goto(`http://127.0.0.1:${server.address().port}/projects/p1/applications/a1/components/web/logs`);
  await b.waitFor(`document.querySelectorAll(".log-line").length > 10`, 15000);
  await sleep(500);
  if (throttle > 1) await b.send("Emulation.setCPUThrottlingRate", { rate: throttle });
  await b.eval(`(() => { window.__long = []; new PerformanceObserver((l) => { for (const e of l.getEntries()) window.__long.push(Math.round(e.duration)); }).observe({ type: "longtask" });
    window.__frames = []; let p = performance.now(); const f = (t) => { window.__frames.push(t - p); p = t; requestAnimationFrame(f); }; requestAnimationFrame(f);
    [...document.querySelectorAll("button")].find((x) => x.innerText === "Follow").click(); })()`);
  const look = `(() => { const el = document.querySelector(".log"); const rows = [...el.querySelectorAll(".log-line")]; const box = el.getBoundingClientRect(); const seen = rows.filter((r) => { const q = r.getBoundingClientRect(); return q.bottom > box.top && q.top < box.bottom; });
    return { rows: rows.length, first: seen[0]?.querySelector(".log-text").innerText.split(" ")[0], last: seen.at(-1)?.querySelector(".log-text").innerText.split(" ")[0], fromEnd: Math.round(el.scrollHeight - el.scrollTop - el.clientHeight), gap: Math.round((seen[0]?.getBoundingClientRect().top ?? 0) - box.top) }; })()`;
  await sleep(3000);
  const start = await b.eval(`window.__long.splice(0)`);
  await b.eval(`window.__frames.length = 0`);
  const states = [];
  let most = 0;
  const watch = async (ms) => { for (let t = 0; t < ms; t += 250) { await sleep(250); const s = await b.eval(look); most = Math.max(most, s.rows); states.push(s); } return states.at(-1); };
  const following = await watch((seconds * 1000) / 3);
  // Up a little: the line being read must stay where it is while lines arrive.
  await b.eval(`document.querySelector(".log").scrollTop -= 3000`);
  await sleep(400);
  const up = await b.eval(look);
  const later = await watch((seconds * 1000) / 3);
  // A long drag through the middle, then back to the end.
  for (let i = 0; i < 20; i++) { await b.eval(`document.querySelector(".log").scrollTop -= 1500`); await sleep(50); }
  const dragged = await b.eval(look);
  await b.eval(`(() => { const el = document.querySelector(".log"); el.scrollTop = el.scrollHeight; })()`);
  const back = await watch((seconds * 1000) / 3);
  const long = await b.eval(`window.__long`), frames = await b.eval(`window.__frames`);
  if (opt.shot) await b.shot(opt.shot);
  const sorted = [...frames].sort((x, y) => x - y);
  console.log(JSON.stringify({ rate, throttle, mostRows: most, following, up, later, stayed: up.first === later.first, dragged, back, longTasksAtStart: start, longTasks: long, frames: frames.length, frameP50: Math.round(sorted[frames.length >> 1]), frameP99: Math.round(sorted[Math.floor(frames.length * 0.99)]), frameMax: Math.round(sorted.at(-1)) }, null, 1));
} finally {
  await b.close();
  server.close();
  server.closeAllConnections();
}
