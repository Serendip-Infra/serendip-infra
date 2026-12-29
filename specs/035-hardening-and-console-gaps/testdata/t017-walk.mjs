// Spec 035 T017: a full install through the wizard in its new look, on the
// empty kind cluster serendip-t035. Spec 033's t014-walk.mjs, with the domain
// step (spec 034), the new words, a phone's width, and Tab through each page.
//
//     node t017-walk.mjs EVIDENCE_DIR FACTS_JSON
//
// WALK_STOP=1 stops at the review, to look at the pages: nothing is installed.
//
// Run by t017-live.py. Neither the setup code nor the password is ever in a
// screenshot or a page text: both are emptied before each, and checked for.
import { appendFileSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { homedir } from "node:os";

const { launch, thunderLogin, sleep } = await import(pathToFileURL(join(homedir(), ".serendip-t018", "cdp.mjs")).href);

const [EV, FACTS] = process.argv.slice(2);
const facts = JSON.parse(readFileSync(FACTS, "utf-8"));
const BASE = process.env.WALK_BASE || "http://localhost:8095";
const NODE = new RegExp(process.env.WALK_NODE || "serendip-t035-control-plane");
mkdirSync(join(EV, "text"), { recursive: true });
const log = (...a) => {
  const line = new Date().toISOString().slice(11, 19) + " " + a.join(" ");
  console.log(line);
  appendFileSync(join(EV, "t017-walk.log"), line + "\n");
};
const failed = [];
const check = (what, good, detail = "") => {
  log((good ? "PASS " : "FAIL ") + what + (detail ? "  " + detail : ""));
  if (!good) failed.push(what);
};

const b = await launch({ width: 1366, height: 900 });
const requests = [];
b.on((m) => {
  if (m.method === "Network.requestWillBeSent" && m.params.request.url.startsWith(BASE)) {
    const h = m.params.request.headers || {};
    // The sign-in callback's one-time code and state are left out.
    const path = m.params.request.url.slice(BASE.length).replace(/^(\/auth\/callback)\?.*$/, "$1?(code and state)");
    requests.push(`${m.params.request.method} ${path}${h.Authorization ? " (Authorization: " + h.Authorization.split(" ")[0] + " …)" : ""}`);
  }
});
const theme = (dark) => b.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: dark ? "dark" : "light" }] });
const size = (width, height) => b.send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile: width < 600 });
/** Tab reaches everything on the page, and each stop shows where it is. */
async function keys(what) {
  const total = await b.eval(`(() => { document.activeElement?.blur(); window.__want = new Set([...document.querySelectorAll("main a[href], main button, main input, main select, main textarea, main summary")].filter((e) => e.checkVisibility() && !e.disabled && !(e.type === "radio" && !e.checked))); return window.__want.size; })()`);
  const hidden = [];
  let left = total;
  for (let i = 0; i < total + 20 && left > 0; i++) {
    for (const type of ["rawKeyDown", "keyUp"]) await b.send("Input.dispatchKeyEvent", { type, key: "Tab", code: "Tab", windowsVirtualKeyCode: 9 });
    const at = await b.eval(`(() => { const e = document.activeElement; if (!e || e === document.body) return null; window.__want.delete(e); const s = getComputedStyle(e); return { seen: (s.outlineStyle !== "none" && parseFloat(s.outlineWidth) > 0) || s.boxShadow !== "none" || (["time", "date", "datetime-local"].includes(e.type) && !e.matches(":focus-visible")) /* on its picker button, where the browser draws the ring */, name: e.innerText || e.id || e.name, left: window.__want.size }; })()`);
    if (!at) continue;
    left = at.left;
    if (!at.seen) hidden.push(at.name);
  }
  check(`${what}: usable by keyboard alone (${total} stops)`, left === 0 && hidden.length === 0, left ? `${left} never reached` : hidden.join(", "));
}
let n = 0;
/** Both themes of what's on screen now, and its text; secrets checked first. */
async function shot(name) {
  n++;
  const id = `t017-${String(n).padStart(2, "0")}-${name}`;
  // Typed secrets never reach a screenshot.
  await b.eval(`(() => { for (const el of document.querySelectorAll("input[type=password], #setup-code")) { el.value = ""; } return true; })()`);
  const text = await b.text();
  const values = await b.eval(`[...document.querySelectorAll("input, textarea")].map(e => e.value).join("\\n")`);
  check(`${id}: neither the code nor the password is on the page`, ![facts.code, facts.password].some((s) => text.includes(s) || values.includes(s)));
  await theme(false);
  await sleep(300);
  await b.shot(join(EV, id + "-light.png"));
  await theme(true);
  await sleep(300);
  await b.shot(join(EV, id + "-dark.png"));
  await size(390, 844);
  await sleep(300);
  await b.shot(join(EV, id + "-phone.png"));
  check(`${id}: a phone never scrolls it sideways`, !(await b.eval(`document.documentElement.scrollWidth > innerWidth`)));
  await size(1366, 900);
  await theme(false);
  writeFileSync(join(EV, "text", id + ".txt"), text);
  log("shot", id);
  return text;
}
const opened = () => b.eval(`(() => { document.querySelectorAll("details").forEach((d) => (d.open = true)); return true; })()`);
const heading = (t) => b.waitFor(`[...document.querySelectorAll("h1")].some(e => e.innerText.trim() === ${JSON.stringify(t)})`, 30000);
const enabled = (t) => b.waitFor(`[...document.querySelectorAll("button")].some(e => e.offsetParent !== null && e.innerText.trim() === ${JSON.stringify(t)} && !e.disabled)`, 30000);
const disabled = (t) => b.eval(`[...document.querySelectorAll("button")].some(e => e.offsetParent !== null && e.innerText.trim() === ${JSON.stringify(t)} && e.disabled)`);
const radio = (label) =>
  b.eval(`(() => { const l = [...document.querySelectorAll("label")].find(e => e.innerText.includes(${JSON.stringify(label)})); const i = l && l.querySelector("input"); if (!i) return false; i.click(); return true; })()`);

try {
  // 1. Any address shows the wizard, not sign-in.
  await b.goto(BASE + "/projects");
  await heading("Set up Serendip");
  check("a new install shows the wizard at /projects, not sign-in", !(await b.eval(`[...document.querySelectorAll("a")].some((e) => e.innerText.trim() === "Sign in")`)));
  await shot("code");
  await keys("the code page");
  // A wrong code first, then the right one, typed with hyphens.
  await b.fill("#setup-code", "WRONG-CODE-0000");
  await b.clickText("Continue");
  await b.waitText("isn't this install's setup code", 10000);
  check("a wrong code is refused on the page", true);
  await b.fill("#setup-code", facts.code.match(/.{1,4}/g).join("-").toLowerCase());
  await b.clickText("Continue");

  // 2. The machine.
  await heading("The machine");
  let t = await shot("machine");
  check("the machine page names the node, the profile and what it lacks", NODE.test(t) && t.includes("edge-1") && /high availability/i.test(t), t.slice(0, 0));
  await keys("the machine page");
  await b.clickText("Next");

  // 3. Fresh or restore.
  await heading("Start fresh or restore");
  await shot("path");
  await keys("fresh or restore");
  await b.clickText("Next");

  // 4. Capabilities.
  await heading("Platform services");
  await shot("capabilities");
  await keys("the services page");
  await opened();
  t = await b.text();
  check("each service names what runs it", ["local-path", "openbao", "kgateway", "openchoreo", "thunderid"].every((x) => t.includes(x)));
  check("what was already there is named", t.includes("Already on this machine") && t.includes("external"));
  log("not available in this version:", (t.match(/Not available in this version/g) || []).length);
  await b.clickText("Next");

  // 5. Packages.
  await heading("Optional packages");
  await sleep(1500);
  await shot("packages");
  await opened();
  t = await b.text();
  check("packages that can't be chosen say why", t.includes("Can't be chosen:"));
  check("packages go by what they do", await b.eval(`(() => { const n = [...document.querySelectorAll(".choice-title")].map((e) => e.innerText).join(" "); return n.includes("Builds from source") && !n.includes("openchoreo-"); })()`));
  await keys("the packages page");
  await b.clickText("Next");

  // 5b. The domain (spec 034): plain HTTP, which a kind cluster can serve.
  await heading("Domain and certificates");
  await shot("domain");
  await keys("the domain page");
  check("plain HTTP can be chosen", await radio("Decide later: plain HTTP"));
  await shot("domain-http");
  await b.clickText("Next");

  // 6. The administrator.
  await heading("The first administrator");
  await b.fill("#setup-admin-user", facts.user);
  await b.fill("#setup-admin-pw1", facts.password);
  await b.fill("#setup-admin-pw2", "not-the-same-" + facts.password);
  await b.clickText("Next");
  await b.waitText("The two passwords differ.", 5000);
  check("passwords that differ are caught", true);
  await b.fill("#setup-admin-pw1", facts.password);
  await b.fill("#setup-admin-pw2", facts.password);
  await b.clickText("Next");

  // 7. Review: the password stays out of the request shown.
  await heading("Review");
  await enabled("Set up Serendip");
  await opened();
  t = await shot("review");
  check("review shows the request with the password hidden", t.includes('"password": "(hidden)"'));
  check("review names the administrator", t.includes(facts.user));
  await keys("the review");
  if (process.env.WALK_STOP) throw new Error("stopped at the review, as asked: nothing is installed");
  const confirmedAt = Date.now();
  await b.clickText("Set up Serendip");

  // 8. Progress, until every service is ready.
  await heading("Installing Serendip");
  await sleep(4000);
  await shot("progress");
  await b.waitFor(`[...document.querySelectorAll("h1")].some(e => e.innerText.trim() === "Serendip is installed")`, 30 * 60 * 1000);
  log(`installed ${Math.round((Date.now() - confirmedAt) / 1000)} s after confirm`);
  await shot("installed");
  check("the setup code is gone from the browser", (await b.eval(`sessionStorage.getItem("serendip-setup-code")`)) === null);

  // 9. Sign in at ThunderID, as the administrator just made.
  await b.clickText("Sign in");
  await thunderLogin(b, facts.user, facts.password);
  await b.waitFor(`[...document.querySelectorAll("h1")].some(e => e.innerText.trim() === "Finish setting up")`, 60000);
  check("sign-in lands on Finish setting up", (await b.url()).endsWith("/setup/finish"));
  await sleep(2000);
  t = await shot("finish");
  check("the backup is recommended and its form starts open", t.includes("Backup (recommended)") && t.includes("Save schedule"));
  await keys("Finish setting up");
  check("Finish waits for the backup or a skip", await disabled("Finish setup"));

  // 10. The currency.
  await b.fill("#finish-currency-code", "lkr");
  await b.clickText("Save currency");
  await b.waitText("Currency saved.", 15000);
  check("the currency is saved", true);

  // 11. Skip the backup: the first click asks and says what's lost.
  await b.clickText("Skip the backup");
  await b.waitText("nothing backs Serendip up", 5000);
  t = await shot("skip-asked");
  check("the first click only asks", await disabled("Finish setup"));
  await b.clickText("Skip it anyway");
  await enabled("Finish setup");
  await shot("skipped");
  await b.clickText("Finish setup");
  await b.waitFor(`location.pathname === "/" && !document.body.innerText.includes("setup isn't finished")`, 60000);
  await sleep(2500);
  t = await shot("overview");
  check("after Finish, the overview without the setup banner", !t.includes("Finish setting up"));
} catch (e) {
  log("ERROR", e.message);
  failed.push(e.message);
  try {
    await shot("error");
  } catch {}
} finally {
  writeFileSync(join(EV, "requests.txt"), requests.join("\n") + "\n");
  await b.close();
}
check("no request URL holds the code", !requests.some((r) => r.includes(facts.code)));
log(failed.length ? `FAILED: ${failed.join("; ")}` : "all passed");
process.exit(failed.length ? 1 : 0);
