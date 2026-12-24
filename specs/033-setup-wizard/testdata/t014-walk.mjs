// Spec 033 T014, criterion 10 (kind part): a person sets up a new install in
// the console, from the first page to signing in, then Finish with the
// backup skipped by the second click. Headless Chrome, as a person would.
//
//     node t014-walk.mjs EVIDENCE_DIR FACTS_JSON
//
// Run by t014-live.py once its install stage has started serendipd on the
// new kind cluster serendip-t033 (console at localhost:8093). FACTS_JSON
// holds the setup code and the password the walk types; neither is ever
// screenshot or written to a page text: the code's field is blanked and the
// password fields are emptied before each screenshot, and every page's text
// is checked for both.
import { appendFileSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { homedir } from "node:os";

const { launch, thunderLogin, sleep } = await import(pathToFileURL(join(homedir(), ".serendip-t018", "cdp.mjs")).href);

const [EV, FACTS] = process.argv.slice(2);
const facts = JSON.parse(readFileSync(FACTS, "utf-8"));
// T017 runs it against a VM through a tunnel: WALK_BASE and WALK_NODE.
const BASE = process.env.WALK_BASE || "http://localhost:8093";
const NODE = new RegExp(process.env.WALK_NODE || "serendip-t033-control-plane");
mkdirSync(join(EV, "text"), { recursive: true });
const log = (...a) => {
  const line = new Date().toISOString().slice(11, 19) + " " + a.join(" ");
  console.log(line);
  appendFileSync(join(EV, "t014-walk.log"), line + "\n");
};
const failed = [];
const check = (what, good, detail = "") => {
  log((good ? "PASS " : "FAIL ") + what + (detail ? "  " + detail : ""));
  if (!good) failed.push(what);
};

const b = await launch({ width: 1280, height: 1400 });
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
let n = 0;
/** Both themes of what's on screen now, and its text; secrets checked first. */
async function shot(name) {
  n++;
  const id = `t014-${String(n).padStart(2, "0")}-${name}`;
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
  await theme(false);
  writeFileSync(join(EV, "text", id + ".txt"), text);
  log("shot", id);
  return text;
}
const heading = (t) => b.waitFor(`[...document.querySelectorAll("h1")].some(e => e.innerText.trim() === ${JSON.stringify(t)})`, 30000);
const enabled = (t) => b.waitFor(`[...document.querySelectorAll("button")].some(e => e.offsetParent !== null && e.innerText.trim() === ${JSON.stringify(t)} && !e.disabled)`, 30000);
const disabled = (t) => b.eval(`[...document.querySelectorAll("button")].some(e => e.offsetParent !== null && e.innerText.trim() === ${JSON.stringify(t)} && e.disabled)`);
const radio = (label) =>
  b.eval(`(() => { const l = [...document.querySelectorAll("label")].find(e => e.innerText.includes(${JSON.stringify(label)})); const i = l && l.querySelector("input"); if (!i) return false; i.click(); return true; })()`);

try {
  // 1. Any address shows the wizard, not sign-in.
  await b.goto(BASE + "/projects");
  await heading("Set up Serendip");
  check("a new install shows the wizard at /projects, not sign-in", !(await b.text()).includes("Sign in with your Serendip identity"));
  await shot("code");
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
  await b.clickText("Next");

  // 3. Fresh or restore.
  await heading("Start fresh or restore");
  await shot("path");
  await b.clickText("Next");

  // 4. Capabilities.
  await heading("Platform services");
  t = await shot("capabilities");
  check("capabilities show recommended choices", t.includes("(recommended)"));
  check("a capability chosen at bootstrap shows what was found", /Found: /.test(t));
  log("not available in this version:", (t.match(/Not available in this version/g) || []).length);
  await b.clickText("Next");

  // 5. Packages.
  await heading("Optional packages");
  await sleep(1500);
  t = await shot("packages");
  check("packages that can't be chosen say why", t.includes("Can't be chosen:"));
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
  await b.eval(`(() => { document.querySelectorAll("details").forEach(d => d.open = true); return true; })()`);
  t = await shot("review");
  check("review shows the request with the password hidden", t.includes('"password": "(hidden)"'));
  check("review names the administrator", t.includes(facts.user));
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
  check("the backup is recommended and its form starts open", t.includes("Serendip's own backup (recommended)") && t.includes("Save schedule"));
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
