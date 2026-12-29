// Spec 035 T030: drives t030-page.mjs in a browser with real mouse and keys, and
// prints what works in each mode.
//   node t030-browser.mjs chrome|firefox [port] [--shots=DIR]
// chrome: the driver of ~/.serendip-t018/cdp.mjs. firefox: geckodriver on 4444.
import { homedir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { writeFileSync } from "node:fs";

const args = process.argv.slice(2), shots = args.find((a) => a.startsWith("--shots="))?.slice(8);
const [which, port = "18130"] = args.filter((a) => !a.startsWith("--"));
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function chrome() {
  const { launch } = await import(pathToFileURL(process.env.CDP ?? join(homedir(), ".serendip-t018/cdp.mjs")).href);
  const b = await launch({ port: 9400 + Math.floor(Math.random() * 20000) });
  const mouse = (type, x, y, buttons = 1) => b.send("Input.dispatchMouseEvent", { type, x, y, button: "left", buttons, clickCount: 1 });
  return {
    name: (await b.send("Browser.getVersion")).product, eval: (e) => b.eval(e), goto: (u) => b.goto(u), shot: (p) => b.shot(p), close: () => b.close(),
    async drag({ x0, x1, y }) { await mouse("mousePressed", x0, y); for (let i = 1; i <= 5; i++) await mouse("mouseMoved", x0 + (x1 - x0) * i / 5, y); await mouse("mouseReleased", x1, y, 0); },
    async type(s) { for (const c of s) await b.send("Input.dispatchKeyEvent", { type: "keyDown", text: c, key: c }).then(() => b.send("Input.dispatchKeyEvent", { type: "keyUp", key: c })); },
    async tree() { const { nodes } = await b.send("Accessibility.getFullAXTree"); return nodes.some((n) => !n.ignored && n.name?.value?.replace(/\u00a0/g, " ").includes("spoken words")); },
  };
}
async function firefox() {
  const call = async (method, path, body) => {
    const r = await fetch("http://127.0.0.1:4444" + path, { method, headers: { "Content-Type": "application/json" }, body: body && JSON.stringify(body) }), j = await r.json();
    if (!r.ok) throw new Error(JSON.stringify(j.value).slice(0, 400));
    return j.value;
  };
  const v = await call("POST", "/session", { capabilities: { alwaysMatch: { browserName: "firefox", "moz:firefoxOptions": { args: ["-headless"] } } } });
  const s = "/session/" + v.sessionId;
  return {
    name: "Firefox/" + v.capabilities.browserVersion, close: () => call("DELETE", s),
    eval: async (e) => { const r = await call("POST", s + "/execute/async", { script: `const d = arguments[0]; (async () => (${e}))().then((v) => d({ v }), (x) => d({ x: String(x) }));`, args: [] }); if (r.x) throw new Error(r.x); return r.v; },
    goto: async (url) => { await call("POST", s + "/url", { url }); await sleep(800); },
    shot: async (p) => writeFileSync(p, Buffer.from(await call("GET", s + "/screenshot"), "base64")),
    drag: ({ x0, x1, y }) => call("POST", s + "/actions", { actions: [{ type: "pointer", id: "m", parameters: { pointerType: "mouse" }, actions: [
      { type: "pointerMove", x: x0, y, duration: 0 }, { type: "pointerDown", button: 0 }, { type: "pointerMove", x: x1, y, duration: 200 }, { type: "pointerUp", button: 0 }] }] }),
    type: (t) => call("POST", s + "/actions", { actions: [{ type: "key", id: "k", actions: [...t].flatMap((value) => [{ type: "keyDown", value }, { type: "keyUp", value }]) }] }),
    tree: async () => "not read (no tool for it in WebDriver)",
  };
}
const b = await (which === "firefox" ? firefox : chrome)();
console.log(`# ${b.name}`);
try {
  for (const mode of ["plain", "override", "fixed"]) {
    const out = {};
    await b.goto(`http://127.0.0.1:${port}/?mode=${mode}`);
    for (let i = 0; i < 40 && !(await b.eval("window.ready === true")); i++) await sleep(100);
    // A part that fails says so, and the rest is still tried.
    const step = async (name, f) => { try { out[name] = await f(); } catch (e) { out[name] = "FAILED: " + e.message.split("\n")[0]; } };
    await step("look", () => b.eval("look()"));
    await step("selection", async () => { await b.drag(await b.eval("target()")); await sleep(200); return b.eval("picked()"); });
    if (shots) await b.shot(join(shots, `${which}-${mode}.png`));
    await step("typed", async () => { await b.type("ls -l"); await sleep(100); return b.eval("typed"); });
    await step("scroll", () => b.eval("scroll()"));
    await step("reader", async () => ({ ...(await b.eval("reader()")), browserTree: await b.tree() }));
    await step("end", () => b.eval("end()"));
    const reports = await b.eval("reports");
    out.cspReports = reports.length + (reports.length ? " " + JSON.stringify([...new Set(reports)]) : "");
    console.log(`\n${mode}`); for (const [k, v] of Object.entries(out)) console.log(`  ${k}: ${typeof v === "object" ? JSON.stringify(v) : v}`);
  }
} finally { await b.close(); }
