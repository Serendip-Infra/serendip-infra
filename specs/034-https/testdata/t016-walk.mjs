// Spec 034 T016: the console's HTTPS pages on serendip-t034, as a person
// uses them, with screenshots in both themes and each page's text.
//
//     node t016-walk.mjs EVIDENCE_DIR settings   the bed's console at https://t034.test
//     node t016-walk.mjs EVIDENCE_DIR wizard     a fresh serendipd on 127.0.0.1:8099
//
// settings: Settings › Domain and certificates (the setting, its steps, the
// certificates, the CA and its per-system steps), a check, the change form on
// ACME, an upload of a test certificate valid 8 days, a certificateHealth rule,
// the switch to the upload (Expiring: the banner and the alert), the switch
// back, the removal through its approval, and the Nodes screen's channel.
// wizard: the setup wizard's Domain and certificates page, its check, ACME
// with a token, and the review. It never confirms.
//
// Headless Chrome runs on a throwaway profile with --ignore-certificate-errors:
// pinning the internal CA by SPKI (--ignore-certificate-errors-spki-list)
// doesn't take, since the console sends its leaf alone (as T015 found) and
// cert-manager gives each reissued leaf a new key. Trust by fingerprint is
// the CLI's (T015) and the CA steps' business, not this walk's. The admin
// password, the setup code, the test key and the typed token never reach a
// screenshot or a page's text: each shot checks first.
//
// The machine's own addresses (LAN, Tailscale) are masked in every
// screenshot and page text: each becomes a documentation address
// (192.0.2.x, 2001:db8::x, and so in sslip.io names), the same one
// throughout, so the pages read as they did. Each shot checks none is left.
import { spawn } from "node:child_process";
import { appendFileSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { networkInterfaces, tmpdir } from "node:os";
import { join } from "node:path";

const [EV, STAGE] = process.argv.slice(2);
const CHROME = "C:/Program Files/Google/Chrome/Application/chrome.exe";
const BED = "https://t034.test";
const PLAIN = "http://127.0.0.1:8098";
const WIZARD = "http://127.0.0.1:8099";
const UPLOAD = "D:/t034/t016/upload";
const PASSWORD = readFileSync("D:/t034/state/admin-password.txt", "utf-8").trim();
const TOKEN = "cf-t016-not-a-real-token";
const KEY = readFileSync(join(UPLOAD, "leaf.key"), "utf-8");
const secrets = [PASSWORD, TOKEN, KEY.split("\n").find((l) => l && !l.startsWith("-----"))];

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

mkdirSync(join(EV, "t016-text"), { recursive: true });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const log = (...a) => {
  const line = new Date().toISOString().slice(11, 19) + " " + a.join(" ");
  console.log(line);
  appendFileSync(join(EV, `t016-walk-${STAGE}.log`), line + "\n");
};
const failed = [];
const check = (what, good, detail = "") => {
  log((good ? "PASS " : "FAIL ") + what + (detail ? "  " + detail : ""));
  if (!good) failed.push(what);
};

async function launch({ width = 1280, height = 1000, port = 9334 } = {}) {
  const profile = mkdtempSync(join(tmpdir(), "t016-chrome-"));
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

let n = STAGE === "wizard" ? 20 : 0;
async function shot(b, name) {
  n++;
  const id = `t016-${String(n).padStart(2, "0")}-${name}`;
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
  writeFileSync(join(EV, "t016-text", id + ".txt"), text);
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

/** Removes the walk's alert rule, if there is one (its delete records an Approval). */
async function removeRule(b) {
  const rules = await apiGet(b, "/v1/alertrules");
  const rule = (rules.items ?? rules).find((r) => r.metadata.name === "t016-certificates");
  if (!rule) return;
  const st = await b.eval(`fetch("/v1/alertrules/${rule.metadata.id}?cascade=true", { method: "DELETE", headers: { "X-Serendip-Csrf": "1" } }).then(async r => r.status + " " + (r.ok ? "" : await r.text()))`);
  log("removed the walk's rule t016-certificates:", st);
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

async function settings() {
  const b = await launch();
  try {
    await signIn(b, "/settings/domain");
    await removeRule(b);
    await heading(b, "Domain and certificates");
    await b.waitText("serendip-console");
    let text = await shot(b, "settings");
    check("the console's address is https://t034.test/", text.includes("https://t034.test/"));
    check("each step is listed", ["Certificates", "The console over TLS", "The gateway", "Apps", "Sign-in"].every((s) => text.includes(s)));
    const ca = await (await fetch(PLAIN + "/v1/platform/https/ca")).json();
    check("the CA's fingerprint is shown as the API gives it", text.includes(ca.sha256));
    check("the CLI's sign-in line is shown", text.includes(`serendip login --server https://t034.test --ca-sha256 ${ca.sha256}`));

    // The CA's per-system steps.
    await b.eval(`(() => { for (const d of document.querySelectorAll("details")) if (/^(Windows|Android)/.test(d.querySelector("summary").innerText)) d.open = true; return true; })()`);
    text = await shot(b, "ca-steps");
    check("Windows' steps mention --ssl-no-revoke", text.includes("--ssl-no-revoke"));

    // The check, on the stored setting.
    await click(b, "Change the domain or certificates");
    await b.waitFor(`!!document.querySelector("form[aria-label='Change the domain and certificates']")`);
    await click(b, "Check");
    await b.waitFor(`document.body.innerText.includes("Every check passed") || document.body.innerText.includes("Some checks need attention")`, 60000);
    text = await shot(b, "change-check");
    check("the check reports on t034.test", text.includes("t034.test"));

    // The form on ACME: staging, Cloudflare, the token never shown.
    await radio(b, "A public CA by ACME");
    await fill(b, "Directory", "https://acme-staging-v02.api.letsencrypt.org/directory");
    await fill(b, "DNS provider", "cloudflare");
    await fill(b, "apiToken", TOKEN);
    // The "Same request" box is a closed disclosure: its text is in textContent, not innerText.
    text = await b.eval("document.body.textContent");
    check("the request shown hides the token", text.includes('"apiToken": "(hidden)"') && !text.includes(TOKEN));
    await shot(b, "change-acme");
    await click(b, "Cancel");

    // An upload of the test certificate (8 days): the form, then the record.
    await click(b, "Upload a certificate");
    await b.waitFor(`!!document.querySelector("form[aria-label='Upload a certificate']")`);
    await shot(b, "upload-form");
    await fill(b, "Certificate, PEM", readFileSync(join(UPLOAD, "leaf.pem"), "utf-8"));
    await fill(b, "Private key, PEM", KEY);
    check("the request shown hides the key", (await b.eval("document.body.textContent")).includes('"key": "(hidden)"') && !(await b.eval("document.body.textContent")).includes(secrets[2]));
    await click(b, "Upload");
    await b.waitText("T016 test upload CA", 30000);
    text = await shot(b, "uploaded");
    check("the upload is on record, not in use", text.includes("No") && text.includes("*.t034.test"));

    // A platform rule for the certificates.
    await b.goto(BED + "/alerts");
    await heading(b, "Platform health");
    await click(b, "New platform rule");
    await fill(b, "Condition", "certificateHealth");
    await fill(b, "Name", "t016-certificates");
    await fill(b, "Summary", "A certificate needs attention (T016)");
    await shot(b, "rule-form");
    await click(b, "Create rule");
    // Created: the form closes and the rule is listed (a refusal keeps the form open).
    await b.waitFor(`!document.querySelector("form[aria-label='New alert rule']")`, 15000);
    await b.waitText("A certificate the platform serves can't be renewed", 15000);
    check("the certificate rule is created", JSON.stringify(await apiGet(b, "/v1/alertrules")).includes("t016-certificates"));

    // Switch to the upload: it's Expiring (8 days, never renewed).
    await b.goto(BED + "/settings/domain");
    await heading(b, "Domain and certificates");
    await click(b, "Change the domain or certificates");
    await radio(b, "A certificate you upload");
    const t0 = Date.now();
    await click(b, "Save");
    let v = await waitReady(b, "the switch to the upload", (x) => ready(x) && x.spec.certificateSource === "imported" && (x.status.certificates ?? []).some((c) => c.source === "imported"));
    log(`switched to the upload in ${Math.round((Date.now() - t0) / 1000)} s`);
    const exp = (v.status.certificates ?? []).filter((c) => c.conditions?.some((x) => x.type === "Expiring" && x.status === "True"));
    check("the uploaded certificate is Expiring", exp.length > 0, exp.map((c) => c.name).join(", "));
    await b.goto(BED + "/");
    await b.waitText("near its end and not renewing", 90000);
    text = await shot(b, "banner");
    check("the banner says so on the overview", text.includes("near its end and not renewing"));
    await b.goto(BED + "/settings/domain");
    await b.waitText("Expiring");
    await shot(b, "settings-imported");
    // The alert fires within a couple of evaluations.
    const rules0 = await apiGet(b, "/v1/alertrules");
    const ruleId = (rules0.items ?? rules0).find((r) => r.metadata.name === "t016-certificates")?.metadata.id;
    let fired = false;
    for (const end = Date.now() + 240000; Date.now() < end && !fired; await sleep(5000)) {
      fired = JSON.stringify(await apiGet(b, "/v1/alerts?state=firing")).includes(ruleId);
    }
    check("the certificateHealth alert fires", fired);
    await b.goto(BED + "/alerts");
    await b.waitText("A certificate needs attention (T016)", 30000);
    await shot(b, "alert-firing");
    await removeRule(b);

    // Back to the internal CA, then remove the upload through its approval.
    await b.goto(BED + "/settings/domain");
    await heading(b, "Domain and certificates");
    await click(b, "Change the domain or certificates");
    await radio(b, "Serendip's internal CA");
    const t1 = Date.now();
    await click(b, "Save");
    v = await waitReady(b, "the switch back", (x) => ready(x) && x.spec.certificateSource === "internalCA" && !(x.status.certificates ?? []).some((c) => c.source === "imported"));
    log(`switched back to the internal CA in ${Math.round((Date.now() - t1) / 1000)} s`);
    await b.goto(BED + "/settings/domain");
    await b.waitText("Remove it");
    await click(b, "Remove it");
    await b.waitText("Delete uploaded certificate");
    await shot(b, "remove-confirm");
    await click(b, "Delete uploaded certificate");
    await b.waitText("None. Upload one", 30000);
    await b.goto(BED + "/");
    await sleep(3000);
    check("the banner is gone", !(await b.text()).includes("near its end"));

    // The Nodes screen's channel, when the bed has Node records (kind has no agent).
    const nodes = await apiGet(b, "/v1/nodes");
    if ((nodes.items ?? nodes).length > 0) {
      await b.goto(BED + "/nodes");
      await b.waitText("Agent channel", 30000);
      await shot(b, "nodes");
    } else log("no Node records on the bed: the channel column is nodes.test.tsx's");
  } finally {
    await b.close();
  }
}

async function wizard() {
  const code = readFileSync("D:/t034/t016/wizard/serendip.db.setup-code", "utf-8").trim();
  secrets.push(code);
  const b = await launch();
  try {
    await b.goto(WIZARD + "/");
    await heading(b, "Set up Serendip");
    await fill(b, "Setup code", code);
    await click(b, "Continue");
    for (const h of ["The machine", "Start fresh or restore", "Platform services", "Optional packages"]) {
      await heading(b, h, 60000);
      await click(b, "Next");
    }
    await heading(b, "Domain and certificates");
    let text = await shot(b, "wizard-domain");
    check("the recommended address name starts selected", await b.eval(`[...document.querySelectorAll("label.checkbox")].some(l => l.innerText.includes("An address name for this machine (recommended)") && l.querySelector("input").checked)`));
    await click(b, "Check");
    await b.waitFor(`document.body.innerText.includes("Every check passed") || document.body.innerText.includes("Some checks need attention")`, 60000);
    text = await shot(b, "wizard-check");
    check("the check names an sslip.io name", text.includes("sslip.io"));

    await radio(b, "Your own domain");
    await fill(b, "Domain", "lab.example.com");
    await radio(b, "A public CA by ACME");
    await fill(b, "DNS provider", "cloudflare");
    await fill(b, "apiToken", TOKEN);
    // The "Same request" box is a closed disclosure: its text is in textContent, not innerText.
    text = await b.eval("document.body.textContent");
    check("the request shown hides the token", text.includes('"apiToken": "(hidden)"') && !text.includes(TOKEN));
    await shot(b, "wizard-acme");
    // The shot emptied the token's field: type it again for the review.
    await fill(b, "apiToken", TOKEN);

    await click(b, "Next");
    await heading(b, "The first administrator");
    await radio(b, "Let Serendip generate one");
    await click(b, "Next");
    await heading(b, "Review");
    await b.waitText("Domain and certificates");
    text = await shot(b, "wizard-review");
    check("review lists the choice", text.includes("https://lab.example.com/, a public CA, by ACME"));
    check("review's request hides the token", (await b.eval("document.body.textContent")).includes('"apiToken": "(hidden)"'));
    check("the setup code isn't in the page", !text.includes(code));
  } finally {
    await b.close();
  }
}

try {
  if (STAGE === "settings") await settings();
  else if (STAGE === "cleanup") {
    const b = await launch();
    try {
      await signIn(b, "/");
      await removeRule(b);
    } finally {
      await b.close();
    }
  }
  else if (STAGE === "wizard") await wizard();
  else throw new Error("stage: settings or wizard");
} catch (e) {
  check("the walk ran to its end", false, String(e.stack || e));
}
log(failed.length === 0 ? "ALL PASS" : `FAILED: ${failed.join("; ")}`);
process.exit(failed.length === 0 ? 0 : 1);
