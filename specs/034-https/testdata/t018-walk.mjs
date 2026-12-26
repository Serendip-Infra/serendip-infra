// Spec 034 T018: the console's part of the live check on serendip-t034, as a
// person uses it, with screenshots in both themes and each page's text.
//
//     node t018-walk.mjs EVIDENCE_DIR check      criterion 4: the check's
//         failures on the page (a name that doesn't resolve, a wrong DNS
//         token, a directory that can't be reached), nothing saved
//     node t018-walk.mjs EVIDENCE_DIR status     criterion 8: the
//         certificates table, each with its issuer, dates and state
//     node t018-walk.mjs EVIDENCE_DIR imported   criterion 16 (console): the
//         switch to the uploaded certificate, the list of what clients must
//         update after it, until Ready
//
// As t016-walk.mjs: headless Chrome on a throwaway profile with
// --ignore-certificate-errors (trust by fingerprint is the CLI's business);
// the admin's password and the typed token never reach a screenshot or a
// page's text; the machine's own addresses are masked in both.
import { spawn } from "node:child_process";
import { appendFileSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { networkInterfaces, tmpdir } from "node:os";
import { join } from "node:path";
import { randomBytes } from "node:crypto";

const [EV, STAGE] = process.argv.slice(2);
const CHROME = "C:/Program Files/Google/Chrome/Application/chrome.exe";
const BED = "https://t034.test";
const PASSWORD = readFileSync("D:/t034/state/admin-password.txt", "utf-8").trim();
const TOKEN = randomBytes(30).toString("base64url").slice(0, 40); // a token's shape, no account's
const secrets = [PASSWORD, TOKEN];

// The machine's addresses and what each is shown as.
const masks = (() => {
  const m = new Map();
  let v4 = 10;
  let v6 = 1;
  for (const a of Object.values(networkInterfaces()).flat()) {
    const addr = a?.address.split("%")[0];
    if (!a || a.internal || !addr || m.has(addr) || addr.startsWith("fe80")) continue;
    m.set(addr, addr.includes(":") ? `2001:db8::${(v6++).toString(16)}` : `192.0.2.${v4++}`);
  }
  for (const [a, d] of [...m]) if (!a.includes(":")) m.set(a.replaceAll(".", "-"), d.replaceAll(".", "-"));
  return [...m].sort((x, y) => y[0].length - x[0].length);
})();
const unmasked = (text) => masks.filter(([a]) => new RegExp(`(?<![0-9a-f:-])${a.replace(/[.]/g, "\\.")}(?![0-9a-f])`, "i").test(text)).map(([a]) => a);

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const log = (...a) => {
  const line = new Date().toISOString().slice(11, 19) + " " + a.join(" ");
  console.log(line);
  appendFileSync(join(EV, `t018-walk-${STAGE}.log`), line + "\n");
};
const failed = [];
const check = (what, good, detail = "") => {
  log((good ? "PASS " : "FAIL ") + what + (detail ? "  " + detail : ""));
  if (!good) failed.push(what);
};

async function launch({ width = 1280, height = 1000, port = 9334 } = {}) {
  const profile = mkdtempSync(join(tmpdir(), "t018-chrome-"));
  const proc = spawn(CHROME, ["--headless=new", `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`, "--no-first-run", "--no-default-browser-check",
    `--window-size=${width},${height}`, "--ignore-certificate-errors", "about:blank"], { stdio: "ignore" });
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

// Sets a field's value the way React notices, found by its label's text.
const fieldJS = (label) => `(() => { const l = [...document.querySelectorAll("label")].find(e => e.innerText.trim() === ${JSON.stringify(label)});
  return l && document.getElementById(l.htmlFor); })()`;
async function fill(b, label, value) {
  const ok = await b.eval(`(() => { const el = ${fieldJS(label)}; if (!el) return false;
    const set = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value").set;
    set.call(el, ${JSON.stringify(value)}); el.dispatchEvent(new Event("input", { bubbles: true })); el.dispatchEvent(new Event("change", { bubbles: true })); return true; })()`);
  if (!ok) throw new Error("no field " + label);
  await sleep(300);
}
async function click(b, text, { exact = true } = {}) {
  const ok = await b.eval(`(() => { const t = ${JSON.stringify(text)};
    const els = [...document.querySelectorAll("button, a")].filter(e => e.offsetParent !== null && !e.disabled);
    const el = els.find(e => e.innerText.trim() === t) || (${!exact} && els.find(e => e.innerText.trim().startsWith(t)));
    if (!el) return false; el.click(); return true; })()`);
  if (!ok) throw new Error("no clickable " + text);
  await sleep(800);
}
async function radio(b, text) {
  const ok = await b.eval(`(() => { const l = [...document.querySelectorAll("label.checkbox")].find(e => e.innerText.includes(${JSON.stringify(text)}));
    const i = l && l.querySelector("input"); if (!i || i.disabled) return false; i.click(); return true; })()`);
  if (!ok) throw new Error("no radio " + text);
  await sleep(400);
}
const heading = (b, t, ms = 30000) =>
  b.waitFor(`[...document.querySelectorAll("h1, h2")].some(e => e.innerText.trim() === ${JSON.stringify(t)})`, ms).catch(async (e) => {
    const said = await b.eval(`[...document.querySelectorAll(".field-error, [role=alert]")].map(e => e.innerText.trim()).filter(Boolean).join(" | ")`).catch(() => "");
    log("no heading", JSON.stringify(t), "; the page says:", JSON.stringify(said));
    throw e;
  });

let n = { check: 0, status: 10, imported: 20 }[STAGE] ?? 30;
async function shot(b, name) {
  n++;
  const id = `t018-${String(n).padStart(2, "0")}-${name}`;
  // Typed secrets never reach a screenshot.
  await b.eval(`(() => { for (const el of document.querySelectorAll("input[type=password], #setup-code, #https-upload-key, #setup-https-upload-key")) {
    const set = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value").set; set.call(el, ""); el.dispatchEvent(new Event("input", { bubbles: true })); } return true; })()`);
  // The machine's addresses, masked in what's shown (text nodes and fields).
  await b.eval(`(() => { const pairs = ${JSON.stringify(masks)};
    const swap = (t) => pairs.reduce((s, [a, d]) => s.replace(new RegExp("(?<![0-9a-f:-])" + a.replace(/[.]/g, "\\\\.") + "(?![0-9a-f])", "gi"), d), t);
    const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    for (let n = w.nextNode(); n; n = w.nextNode()) { const v = swap(n.nodeValue); if (v !== n.nodeValue) n.nodeValue = v; }
    for (const el of document.querySelectorAll("input, textarea, option")) { const v = swap(el.value); if (v !== el.value) el.value = v; }
    return true; })()`);
  await sleep(300);
  const text = await b.text();
  const left = unmasked(text + "\n" + (await b.eval(`[...document.querySelectorAll("input, textarea, option")].map(e => e.value + " " + e.textContent).join("\\n")`)));
  check(`${id}: none of the machine's addresses on the page`, left.length === 0, left.length ? `${left.length} left` : "");
  const values = await b.eval(`[...document.querySelectorAll("input, textarea")].map(e => e.value).join("\\n")`);
  check(`${id}: no password, token or key on the page`, !secrets.some((s) => s && (text.includes(s) || values.includes(s))));
  for (const dark of [false, true]) {
    await b.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: dark ? "dark" : "light" }] });
    await sleep(300);
    await b.fullShot(join(EV, `${id}-${dark ? "dark" : "light"}.png`));
  }
  await b.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: "light" }] });
  writeFileSync(join(EV, "t018-text", id + ".txt"), text);
  log("shot", id);
  return text;
}

async function signIn(b, path) {
  await b.goto(BED + path);
  await b.waitFor(`!!document.querySelector("input[type=password]") || [...document.querySelectorAll("a, button")].some(e => e.innerText.trim() === "Sign in")`, 30000).catch(async (e) => {
    log("at", await b.eval("location.href").catch(() => "?"), "showing:", JSON.stringify((await b.text().catch(() => "")).slice(0, 400)));
    throw e;
  });
  if (!(await b.eval(`!!document.querySelector("input[type=password]")`))) await click(b, "Sign in");
  await b.waitFor(`!!document.querySelector("input[type=password]")`, 60000);
  check("sign-in is at https://identity.t034.test", (await b.eval("location.origin")) === "https://identity.t034.test");
  await b.eval(`(() => { const set = (el, v) => { Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value").set.call(el, v); el.dispatchEvent(new Event("input", { bubbles: true })); };
    set(document.querySelector("input[name=username], input#username, input[type=text], input[type=email]"), "admin");
    set(document.querySelector("input[type=password]"), ${JSON.stringify(PASSWORD)});
    const btn = [...document.querySelectorAll("button")].find(e => e.innerText.trim().toLowerCase() === "sign in"); btn.click(); return true; })()`);
  await sleep(2500);
  await b.eval(`(() => { const p = document.querySelector("input[type=password]"); if (p) p.value = ""; return true; })()`).catch(() => {});
  await b.waitFor(`location.origin === ${JSON.stringify(BED)} && !!document.querySelector("nav.rail")`, 60000);
  log("signed in at", await b.eval("location.href"));
}

/** The setting as the console reads it, from the browser's session. */
const apiGet = (b, path) => b.eval(`fetch(${JSON.stringify(path)}, { headers: { "X-Serendip-Csrf": "1" } }).then(r => r.json())`);

async function waitReady(b, what, test, ms = 300000) {
  const end = Date.now() + ms;
  let v;
  while (Date.now() < end) {
    v = await apiGet(b, "/v1/platform/https");
    if (test(v)) return v;
    await sleep(3000);
  }
  throw new Error(`timed out waiting for ${what}: ${JSON.stringify(v?.status?.conditions)}`);
}
const ready = (v) => v.status.observedGeneration === v.generation && v.status.conditions?.some((c) => c.type === "Ready" && c.status === "True");


async function openChange(b) {
  await signIn(b, "/settings/domain");
  await heading(b, "Domain and certificates");
  await b.waitText("serendip-console");
  await click(b, "Change the domain or certificates");
  await b.waitFor(`!!document.querySelector("form[aria-label='Change the domain and certificates']")`);
}

async function runCheck(b) {
  const why = await b.eval(`(() => { const btn = [...document.querySelectorAll("button")].find(e => e.innerText.trim() === "Check");
    if (!btn || !btn.disabled) return "";
    return [...document.querySelectorAll("label")].map(l => { const el = document.getElementById(l.htmlFor);
      return el ? l.innerText.trim() + "=" + (el.type === "password" ? "(" + el.value.length + ")" : el.value) : ""; }).filter(Boolean).join(" | "); })()`);
  if (why) log("Check is disabled; the fields:", why);
  await click(b, "Check");
  await b.waitFor(`document.body.innerText.includes("Every check passed") || document.body.innerText.includes("Some checks need attention")`, 60000);
  return b.text();
}

async function checkStage() {
  const b = await launch();
  try {
    await openChange(b);
    const gen0 = (await apiGet(b, "/v1/platform/https")).generation;
    // A name that doesn't resolve.
    await radio(b, "Your own domain");
    await fill(b, "Domain", "t018-norecord.test");
    await radio(b, "Serendip's internal CA");
    let text = await runCheck(b);
    check("the page reports the console's name doesn't resolve", text.includes("t018-norecord.test (the console) doesn't resolve"));
    await shot(b, "check-norecord");
    // A wrong DNS token: Cloudflare refuses it.
    await fill(b, "Domain", "t034.test");
    await radio(b, "A public CA by ACME");
    await fill(b, "Directory", "https://acme-staging-v02.api.letsencrypt.org/directory");
    await fill(b, "DNS provider", "cloudflare");
    await fill(b, "apiToken", TOKEN);
    text = await runCheck(b);
    check("the page reports Cloudflare refusing the token", text.includes("Cloudflare refused the token"));
    await shot(b, "check-token");
    // A directory that can't be reached.
    await fill(b, "apiToken", TOKEN); // shot() empties typed secrets
    await fill(b, "Directory", "other");
    await fill(b, "Directory URL", "https://acme.t018.invalid/directory");
    text = await runCheck(b);
    check("the page reports the directory unreachable", text.includes("the directory didn't answer in time") || text.includes("acme.t018.invalid"));
    await shot(b, "check-directory");
    await click(b, "Cancel");
    const gen1 = (await apiGet(b, "/v1/platform/https")).generation;
    check("nothing was saved (the generation is unchanged)", gen0 === gen1, `${gen0} -> ${gen1}`);
  } finally {
    await b.close();
  }
}

async function statusStage() {
  const b = await launch();
  try {
    await signIn(b, "/settings/domain");
    await heading(b, "Domain and certificates");
    await b.waitText("serendip-console");
    const certs = (await apiGet(b, "/v1/platform/certificates")).certificates;
    const text = await shot(b, "certificates");
    for (const c of certs) check(`${c.name}: its issuer is on the page`, text.includes(c.issuer ?? "(none)"), c.issuer);
  } finally {
    await b.close();
  }
}

async function importedStage() {
  const b = await launch();
  try {
    await openChange(b);
    await radio(b, "A certificate you upload");
    const t0 = Date.now();
    await click(b, "Save");
    await b.waitText("What clients must update", 30000);
    let text = await shot(b, "client-updates");
    check("the page lists what clients must update after the change", ["Browsers and devices", "The CLI", "Agents"].every((s) => text.includes(s)));
    check("the CLI's line says to trust the new root", text.includes("--reset-trust"));
    const v = await waitReady(b, "the switch to the upload", (x) => ready(x) && x.spec.certificateSource === "imported" && (x.status.certificates ?? []).some((c) => c.source === "imported"));
    log(`switched to the upload in ${Math.round((Date.now() - t0) / 1000)} s`);
    await click(b, "Done");
    await b.goto(BED + "/settings/domain");
    await b.waitText("Expiring", 60000);
    text = await shot(b, "settings-imported");
    check("the uploaded certificate is served and Expiring", text.includes("T018 test CA") && text.includes("Expiring"));
  } finally {
    await b.close();
  }
}

mkdirSync(join(EV, "t018-text"), { recursive: true });
await { check: checkStage, status: statusStage, imported: importedStage }[STAGE]();
log(failed.length ? `FAILED: ${failed.join("; ")}` : "all passed");
process.exit(failed.length ? 1 : 0);
