// What walk.mjs needs: two headless browsers, the API and ThunderID's pages. Run from the WORKDIR of up.py.
// On a real domain (T018): WALK_URL is the console's address, WALK_MAP Chrome's host rules, WALK_LOG a command that
// prints serendipd's log. facts.json then has the administrator's password, and the API is asked from their own browser.
import { execSync } from "node:child_process";
import { homedir } from "node:os"; import { join } from "node:path"; import { pathToFileURL } from "node:url"; import { readFileSync, writeFileSync, mkdirSync } from "node:fs"; import { randomBytes } from "node:crypto";
export const cdp = await import(pathToFileURL(join(homedir(), ".serendip-t018/cdp.mjs")).href);
export const { sleep } = cdp;
export const O = process.env.WALK_URL ?? "http://localhost:8098"; const real = !!process.env.WALK_URL;
export const log = () => (process.env.WALK_LOG ? execSync(process.env.WALK_LOG, { maxBuffer: 1 << 28 }).toString() : readFileSync("serendipd.log", "utf8"));
const F = "facts.json"; export const facts = JSON.parse(readFileSync(F)); export const save = (x) => { Object.assign(facts, x); writeFileSync(F, JSON.stringify(facts)); };
mkdirSync("shots", { recursive: true });
export const browser = (port, w = 1366, h = 860) => cdp.launch({ port, width: w, height: h, args: ["--host-resolver-rules=" + (process.env.WALK_MAP ?? "MAP identity.localhost 127.0.0.1:30180")] });
let K; const own = async (m, p, body) => { if (!K) { K = await browser(9343); if (!(await signIn(K, "admin", facts.admin, "/people"))) throw new Error("the administrator can't sign in"); }
  const r = await K.eval(`fetch(${JSON.stringify(p)}, { method: ${JSON.stringify(m)}, headers: { "X-Serendip-Csrf": "1", "Content-Type": "application/json" }${body ? `, body: ${JSON.stringify(JSON.stringify(body))}` : ""} }).then(async (r) => ({ s: r.status, t: await r.text() }))`); return { s: r.s, b: r.t ? JSON.parse(r.t) : null }; };
export const done = async () => { if (K) await K.close(); };
export const api = async (m, p, body) => { if (real) return own(m, p, body); const r = await fetch(O + p, { method: m, headers: { Authorization: "Bearer " + facts.key, "Content-Type": "application/json" }, ...(body ? { body: JSON.stringify(body) } : {}) }); const t = await r.text(); return { s: r.status, b: t ? JSON.parse(t) : null }; };
export const pw = () => "T016-" + randomBytes(15).toString("base64url");
let bad = 0; export const failed = () => bad;
export const check = (w, ok, d = "") => { if (!ok) bad++; console.log((ok ? "PASS " : "FAIL ") + w + (ok ? "" : " " + JSON.stringify(d).slice(0, 500))); };
/** Chooses a password on ThunderID's page, reached by link. */
export async function choose(b, url, password) {
  await b.goto(url); await b.waitFor(`document.querySelectorAll("input[type=password]").length > 0`, 25000);
  await sleep(500);
  const n = await b.eval(`document.querySelectorAll("input[type=password]").length`);
  await b.eval(`(() => { for (const el of document.querySelectorAll("input[type=password]")) { Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(el, ${JSON.stringify(password)}); el.dispatchEvent(new Event("input", { bubbles: true })); el.dispatchEvent(new Event("change", { bubbles: true })); } })()`);
  await b.eval(`[...document.querySelectorAll("button")].find((x) => /set password|continue|submit/i.test(x.innerText)).click()`);
  return n;
}
export const wipe = (b) => b.eval(`document.querySelectorAll("input[type=password]").forEach((e) => (e.value = ""))`).catch(() => {});
export async function signIn(b, user, password, at = "/") {
  await b.goto(O + at); await cdp.thunderLogin(b, user, password);
  for (let i = 0; i < 20 && !(await b.url()).startsWith(O + "/"); i++) await sleep(500);
  return (await b.url()).startsWith(O) && !(await b.url()).includes("/signin");
}
