// What walk.mjs needs: two headless browsers, the API and ThunderID's pages. Run from the WORKDIR of up.py.
import { homedir } from "node:os"; import { join } from "node:path"; import { pathToFileURL } from "node:url"; import { readFileSync, writeFileSync, mkdirSync } from "node:fs"; import { randomBytes } from "node:crypto";
export const cdp = await import(pathToFileURL(join(homedir(), ".serendip-t018/cdp.mjs")).href);
export const { sleep } = cdp;
export const O = "http://localhost:8098";
const F = "facts.json"; export const facts = JSON.parse(readFileSync(F)); export const save = (x) => { Object.assign(facts, x); writeFileSync(F, JSON.stringify(facts)); };
mkdirSync("shots", { recursive: true });
export const browser = (port, w = 1366, h = 860) => cdp.launch({ port, width: w, height: h, args: ["--host-resolver-rules=MAP identity.localhost 127.0.0.1:30180"] });
export const api = async (m, p, body) => { const r = await fetch(O + p, { method: m, headers: { Authorization: "Bearer " + facts.key, "Content-Type": "application/json" }, ...(body ? { body: JSON.stringify(body) } : {}) }); const t = await r.text(); return { s: r.status, b: t ? JSON.parse(t) : null }; };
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
