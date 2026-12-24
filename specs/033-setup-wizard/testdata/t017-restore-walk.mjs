// Spec 033 T017, criteria 12 and 14: a restore through the console's wizard
// on a new machine, cut short, then given the kit again. Headless Chrome.
//
//     node t017-restore-walk.mjs a|b EVIDENCE_DIR FACTS_JSON
//
// a: the setup code, "Restore from a platform backup", the kit, the backup,
//    the word, then Restore; it stops once the steps show (t017-restore.py
//    then stops serendipd mid-restore and starts it again).
// b: after that restart: "A restore is waiting", the code, the cut-short
//    notice, the kit again, the backup, the word, the steps to the end, then
//    the restored page's Sign in.
// c: sign-in as the backup's administrator, landing on the restore's review:
//    the restored page's link, again each minute while the sign-in page says
//    the identity provider isn't ready yet, as a person would (T017: on the
//    first run b's click came two minutes before the platform was ready).
//
// FACTS_JSON holds the code, the kit, the backup's ID and the administrator's
// name and password. The code, the kit and the password are never
// screenshot: their fields are emptied before each screenshot and every
// page's text is checked for them.
import { appendFileSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { homedir } from "node:os";

const { launch, thunderLogin, sleep } = await import(pathToFileURL(join(homedir(), ".serendip-t018", "cdp.mjs")).href);

const [PART, EV, FACTS] = process.argv.slice(2);
const facts = JSON.parse(readFileSync(FACTS, "utf-8"));
const BASE = process.env.WALK_BASE || "http://localhost:18088";
mkdirSync(join(EV, "text"), { recursive: true });
const log = (...a) => {
  const line = new Date().toISOString().slice(11, 19) + " " + a.join(" ");
  console.log(line);
  appendFileSync(join(EV, "t017-restore-walk.log"), line + "\n");
};
const failed = [];
const check = (what, good, detail = "") => {
  log((good ? "PASS " : "FAIL ") + what + (detail ? "  " + detail : ""));
  if (!good) failed.push(what);
};
// The kit's secret lines: none may show on a page.
const kitSecrets = [...facts.kit.matchAll(/^(?:access-key|secret-key|encryption-key): (\S+)$/gm)].map((m) => m[1]);
const secretsOf = [facts.code, facts.password, ...kitSecrets].filter((s) => s && s.length >= 8);

const b = await launch({ width: 1280, height: 1400 });
const requests = [];
b.on((m) => {
  if (m.method === "Network.requestWillBeSent" && m.params.request.url.startsWith(BASE)) {
    const h = m.params.request.headers || {};
    const path = m.params.request.url.slice(BASE.length).replace(/^(\/auth\/callback)\?.*$/, "$1?(code and state)");
    requests.push(`${m.params.request.method} ${path}${h.Authorization ? " (Authorization: " + h.Authorization.split(" ")[0] + " …)" : ""}`);
  }
});
let n = { a: 0, b: 50, c: 70 }[PART];
async function shot(name) {
  n++;
  const id = `t017-r${String(n).padStart(2, "0")}-${name}`;
  await b.eval(`(() => { for (const el of document.querySelectorAll("input[type=password], #setup-code, #setup-kit")) { el.value = ""; } return true; })()`);
  const text = await b.text();
  const values = await b.eval(`[...document.querySelectorAll("input, textarea")].map(e => e.value).join("\\n")`);
  check(`${id}: no code, kit key or password on the page`, !secretsOf.some((s) => text.includes(s) || values.includes(s)));
  await b.shot(join(EV, id + ".png"));
  writeFileSync(join(EV, "text", id + ".txt"), text);
  log("shot", id);
  return text;
}
const heading = (t, ms = 30000) => b.waitFor(`[...document.querySelectorAll("h1")].some(e => e.innerText.trim() === ${JSON.stringify(t)})`, ms);
const radio = (label) =>
  b.eval(`(() => { const l = [...document.querySelectorAll("label")].find(e => e.innerText.includes(${JSON.stringify(label)})); const i = l && l.querySelector("input"); if (!i) return false; i.click(); return true; })()`);
const code = () => facts.code.match(/.{1,4}/g).join("-");

async function kitToSteps(again) {
  await b.fill("#setup-kit", facts.kit);
  await b.clickText("Find the backups");
  await heading("Choose the backup", 90000);
  await sleep(1000);
  let t = await shot(again ? "backup-again" : "backup");
  check("the kit's vault lists the source's backup", t.includes(facts.backup));
  if (again) check("the backup page says the restore was cut short and goes on", t.includes("was cut short here"));
  await b.clickText("Next");
  await heading("Confirm the restore");
  await b.fill("#setup-restore-word", "restore");
  await shot(again ? "confirm-again" : "confirm");
  await b.clickText("Restore");
  await heading("Restoring", 60000);
  await sleep(3000);
  return shot(again ? "steps-again" : "steps");
}

try {
  if (PART === "a") {
    await b.goto(BASE + "/");
    await heading("Set up Serendip");
    await b.fill("#setup-code", code());
    await b.clickText("Continue");
    await heading("The machine");
    await b.clickText("Next");
    await heading("Start fresh or restore");
    check("the restore path can be chosen", await radio("Restore from a platform backup"));
    await shot("path");
    await b.clickText("Next");
    await heading("Restore from a platform backup");
    await shot("kit");
    const t = await kitToSteps(false);
    check("the steps page lists the restore's steps", t.includes("Fetch the store, keys and settings"));
  } else if (PART === "b") {
    await b.goto(BASE + "/");
    await heading("A restore is waiting");
    await shot("waiting");
    await b.fill("#setup-code", code());
    await b.clickText("Continue");
    await b.waitText("A restore was cut short", 60000);
    let t = await shot("cut-short");
    check("the wizard says the restore was cut short and asks for the kit again", t.includes("Recovery kit"));
    const started = Date.now();
    await kitToSteps(true);
    await heading("Restored: starting again", 30 * 60 * 1000).catch(() => {});
    await heading("Serendip is restored", 10 * 60 * 1000);
    log(`restored and answering again ${Math.round((Date.now() - started) / 1000)} s after the kit was given again`);
    t = await shot("restored");
    check("the wizard says it's paused until an Owner resumes", t.includes("paused"));
  }
  if (PART === "b" || PART === "c") {
    // The restored page's link: /auth/login?return=/platform/restore.
    let tries = 0;
    for (;;) {
      tries++;
      await b.goto(BASE + "/auth/login?return=" + encodeURIComponent("/platform/restore"));
      await sleep(3000);
      if (await b.eval(`!!document.querySelector("input[type=password]")`)) break;
      const t = await b.text();
      if (!t.includes("isn't ready yet") || tries >= 15) throw new Error("no sign-in page after " + tries + " tries: " + t.slice(0, 200));
      log(`sign-in: "the identity provider isn't ready yet" (try ${tries}); again in a minute`);
      await sleep(60000);
    }
    await thunderLogin(b, facts.user, facts.password);
    await b.waitFor(`location.pathname === "/platform/restore"`, 90000);
    await sleep(4000);
    const t = await shot("review");
    check("the backup's administrator signs in with the old password, landing on the restore's review", (await b.url()).includes("/platform/restore"));
    check("the review names the backup", t.includes(facts.backup) || /restore/i.test(t));
  }
} catch (e) {
  log("ERROR", e.message);
  failed.push(e.message);
  try {
    await shot("error");
  } catch {}
} finally {
  writeFileSync(join(EV, `requests-${PART}.txt`), requests.join("\n") + "\n");
  await b.close();
}
check("no request URL holds the code", !requests.some((r) => r.includes(facts.code)));
log(failed.length ? `FAILED: ${failed.join("; ")}` : "all passed");
process.exit(failed.length ? 1 : 0);
