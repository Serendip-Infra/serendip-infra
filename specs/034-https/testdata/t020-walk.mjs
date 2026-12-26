// Spec 034 T020: criterion 17's console half on Google Cloud, as a person sees it, with screenshots in both
// themes and each page's text.
//
//     node t020-walk.mjs EVIDENCE_DIR WORKDIR SOCKS_PORT SPKI_LIST
//
// Headless Chrome on a throwaway profile reaches t034-p's names through an SSH SOCKS proxy on t034-p
// (ssh -D SOCKS_PORT), so they resolve and connect as they do on the VMs' network. Instead of ignoring every
// certificate error (t018-walk.mjs), it accepts only the keys in SPKI_LIST (comma-separated base64 SHA-256 of
// the console's and the wildcard's keys, read on t034-p by t020-live.py's walk stage):
// --ignore-certificate-errors-spki-list. It signs in at https://<address name>/ as the administrator
// (WORKDIR/admin-password.txt), then:
//   domain   Settings › Domain and certificates: the notice for SingleNodeEndpoints (three Nodes, the names on
//            one machine) and the one for the address name
//   nodes    Nodes: the three machines, each on the TLS agent channel
// The password never reaches a screenshot or a page's text; the VMs' public addresses (WORKDIR/facts.json)
// are masked if they show.
import { spawn } from "node:child_process";
import { appendFileSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const [EV, WORK, SOCKS, SPKI] = process.argv.slice(2);
const CHROME = "C:/Program Files/Google/Chrome/Application/chrome.exe";
const facts = JSON.parse(readFileSync(join(WORK, "facts.json"), "utf-8"));
const DOMAIN = facts.ips.p.replaceAll(".", "-") + ".sslip.io";
const BED = "https://" + DOMAIN;
const PASSWORD = readFileSync(join(WORK, "admin-password.txt"), "utf-8").trim();
const masks = (facts.public || []).flatMap((a, i) => [[a, `198.51.100.${i + 1}`], [a.replaceAll(".", "-"), `198-51-100-${i + 1}`]]);
const unmasked = (text) => masks.filter(([a]) => text.includes(a)).map(([a]) => a);

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const log = (...a) => {
  const line = new Date().toISOString().slice(11, 19) + " " + a.join(" ");
  console.log(line);
  appendFileSync(join(EV, "t020-walk.log"), line + "\n");
};
const failed = [];
const check = (what, good, detail = "") => {
  log((good ? "PASS " : "FAIL ") + what + (detail ? "  " + detail : ""));
  if (!good) failed.push(what);
};

async function launch({ width = 1280, height = 1000, port = 9335 } = {}) {
  const profile = mkdtempSync(join(tmpdir(), "t020-chrome-"));
  const proc = spawn(CHROME, ["--headless=new", `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`, "--no-first-run", "--no-default-browser-check",
    `--window-size=${width},${height}`, `--proxy-server=socks5://127.0.0.1:${SOCKS}`, `--ignore-certificate-errors-spki-list=${SPKI}`, "about:blank"], { stdio: "ignore" });
  let targets;
  for (let i = 0; i < 50; i++) {
    try { targets = await (await fetch(`http://127.0.0.1:${port}/json`)).json(); break; } catch { await sleep(200); }
  }
  const ws = new WebSocket(targets.find((t) => t.type === "page").webSocketDebuggerUrl);
  await new Promise((r) => ws.addEventListener("open", r, { once: true }));
  let id = 0;
  const pending = new Map();
  ws.addEventListener("message", (ev) => {
    const m = JSON.parse(ev.data);
    if (m.id && pending.has(m.id)) {
      const { res, rej } = pending.get(m.id);
      pending.delete(m.id);
      m.error ? rej(new Error(JSON.stringify(m.error))) : res(m.result);
    }
  });
  const send = (method, params = {}) => new Promise((res, rej) => {
    const i = ++id;
    pending.set(i, { res, rej });
    ws.send(JSON.stringify({ id: i, method, params }));
  });
  await send("Page.enable");
  await send("Runtime.enable");
  const metrics = (h) => send("Emulation.setDeviceMetricsOverride", { width, height: h, deviceScaleFactor: 1, mobile: false });
  await metrics(height);
  const b = {
    send,
    async eval(expr) {
      const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
      if (r.exceptionDetails) throw new Error(r.exceptionDetails.text + " " + (r.exceptionDetails.exception?.description || ""));
      return r.result.value;
    },
    async goto(url) { await send("Page.navigate", { url }); await sleep(1500); },
    async waitFor(expr, ms = 30000) {
      const end = Date.now() + ms;
      while (Date.now() < end) {
        try { if (await b.eval(expr)) return true; } catch {}
        await sleep(300);
      }
      throw new Error("timed out waiting for: " + expr);
    },
    waitText: (t, ms) => b.waitFor(`document.body && document.body.innerText.includes(${JSON.stringify(t)})`, ms),
    text: () => b.eval("document.body.innerText"),
    async fullShot(path) {
      const h = await b.eval("Math.max(document.documentElement.scrollHeight, document.body.scrollHeight)");
      await metrics(Math.min(Math.max(h, height), 16000));
      await sleep(300);
      const r = await send("Page.captureScreenshot", { format: "png" });
      writeFileSync(path, Buffer.from(r.data, "base64"));
      await metrics(height);
    },
    async close() { try { await send("Browser.close"); } catch {} ws.close(); proc.kill(); },
  };
  return b;
}

let n = 0;
async function shot(b, name) {
  n++;
  const id = `t020-${String(n).padStart(2, "0")}-${name}`;
  await b.eval(`(() => { for (const el of document.querySelectorAll("input[type=password]")) el.value = ""; return true; })()`);
  await b.eval(`(() => { const pairs = ${JSON.stringify(masks)};
    const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    for (let n = w.nextNode(); n; n = w.nextNode()) { let v = n.nodeValue; for (const [a, d] of pairs) v = v.split(a).join(d); if (v !== n.nodeValue) n.nodeValue = v; }
    return true; })()`);
  await sleep(300);
  const text = await b.text();
  check(`${id}: none of the VMs' public addresses on the page`, unmasked(text).length === 0);
  check(`${id}: no password on the page`, !text.includes(PASSWORD));
  for (const dark of [false, true]) {
    await b.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: dark ? "dark" : "light" }] });
    await sleep(300);
    await b.fullShot(join(EV, `${id}-${dark ? "dark" : "light"}.png`));
  }
  await b.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: "light" }] });
  writeFileSync(join(EV, "t020-text", id + ".txt"), text);
  log("shot", id);
  return text;
}

async function click(b, text) {
  const ok = await b.eval(`(() => { const t = ${JSON.stringify(text)};
    const el = [...document.querySelectorAll("button, a")].find(e => e.offsetParent !== null && !e.disabled && e.innerText.trim() === t);
    if (!el) return false; el.click(); return true; })()`);
  if (!ok) throw new Error("no clickable " + text);
  await sleep(800);
}

async function signIn(b, path) {
  await b.goto(BED + path);
  await b.waitFor(`!!document.querySelector("input[type=password]") || [...document.querySelectorAll("a, button")].some(e => e.innerText.trim() === "Sign in")`, 60000).catch(async (e) => {
    log("at", await b.eval("location.href").catch(() => "?"), "showing:", JSON.stringify((await b.text().catch(() => "")).slice(0, 400)));
    throw e;
  });
  if (!(await b.eval(`!!document.querySelector("input[type=password]")`))) await click(b, "Sign in");
  await b.waitFor(`!!document.querySelector("input[type=password]")`, 60000);
  check(`sign-in is at https://identity.${DOMAIN}`, (await b.eval("location.origin")) === `https://identity.${DOMAIN}`);
  await b.eval(`(() => { const set = (el, v) => { Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value").set.call(el, v); el.dispatchEvent(new Event("input", { bubbles: true })); };
    set(document.querySelector("input[name=username], input#username, input[type=text], input[type=email]"), "admin");
    set(document.querySelector("input[type=password]"), ${JSON.stringify(PASSWORD)});
    const btn = [...document.querySelectorAll("button")].find(e => e.innerText.trim().toLowerCase() === "sign in"); btn.click(); return true; })()`);
  await sleep(2500);
  await b.eval(`(() => { const p = document.querySelector("input[type=password]"); if (p) p.value = ""; return true; })()`).catch(() => {});
  await b.waitFor(`location.origin === ${JSON.stringify(BED)} && !!document.querySelector("nav.rail")`, 60000);
  log("signed in at", await b.eval("location.href"));
}

const apiGet = (b, path) => b.eval(`fetch(${JSON.stringify(path)}, { headers: { "X-Serendip-Csrf": "1" } }).then(r => r.json())`);

mkdirSync(join(EV, "t020-text"), { recursive: true });
const b = await launch();
try {
  await signIn(b, "/settings/domain");
  await b.waitFor(`[...document.querySelectorAll("h1, h2")].some(e => e.innerText.trim() === "Domain and certificates")`, 30000);
  const v = await apiGet(b, "/v1/platform/https");
  const single = v.status.conditions.find((c) => c.type === "SingleNodeEndpoints");
  await b.waitText(single.message, 30000);
  const text = await shot(b, "domain");
  check("the API (read by the console's session) says SingleNodeEndpoints True with three Nodes", single.status === "True" && single.message.startsWith("3 Nodes run"), single.message);
  // The help sentence after the message: the build T020 ran (e8c6c42) said the first; T020 reworded it, since it
  // repeated the message, to the second.
  check("the page shows that message and what it means", text.includes(single.message) &&
    (text.includes("Every name points at one machine: if it stops, the platform's addresses stop answering, whatever the other machines do.") ||
      text.includes("The console, sign-in and every app are reached through that machine alone, whatever the other machines run.")));
  check("the page shows the address name's notice too", text.includes("sslip.io's public DNS answers this name"));

  await b.goto(BED + "/nodes");
  await b.waitFor(`document.querySelectorAll("tbody tr").length >= 3`, 30000);
  await sleep(1000);
  const nodes = await shot(b, "nodes");
  for (const m of ["t034-p", "t034-n2", "t034-n3"]) check(`the Nodes page lists ${m}`, nodes.includes(m));
  const rows = await b.eval(`[...document.querySelectorAll("tbody tr")].map(r => r.innerText)`);
  check("each of the three is on the TLS agent channel", rows.filter((r) => /t034-(p|n2|n3)\./.test(r) && /\bTLS\b/.test(r)).length === 3, `${rows.length} rows`);
} finally {
  await b.close();
}
log(failed.length ? `FAILED: ${failed.join("; ")}` : "all passed");
process.exit(failed.length ? 1 : 0);
