// Spec 038 T016: the console's platform backup pages, walked in headless
// Chrome as a person would, in light and dark.
//
//     node t016-walk.mjs backup|paused EVIDENCE_DIR [VAULT_ID]
//
// Run by t016-live.py, against the serendipd it started on a copy of the dev
// store at localhost:8088. It signs in as admin through ThunderID. Each step
// is screenshot in both themes (t016-NN-*-light.png, -dark.png); every page's
// text goes to EVIDENCE_DIR/text and every request to requests-STAGE.txt.
// The recovery kit is never screenshot readable: its block is blurred first.
import { appendFileSync, mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { homedir } from "node:os";

const { launch, thunderLogin, sleep } = await import(pathToFileURL(join(homedir(), ".serendip-t018", "cdp.mjs")).href);

const [stage, EV, VAULT] = process.argv.slice(2);
const BASE = "http://localhost:8088";
mkdirSync(join(EV, "text"), { recursive: true });
const log = (...a) => {
  const line = new Date().toISOString().slice(11, 19) + " " + a.join(" ");
  console.log(line);
  appendFileSync(join(EV, "t016-walk.log"), line + "\n");
};
const failed = [];
const check = (what, good, detail = "") => {
  log((good ? "PASS " : "FAIL ") + what + (detail ? "  " + detail : ""));
  if (!good) failed.push(what);
};

const b = await launch({ width: 1280, height: 1400 });
const requests = [];
b.on((m) => {
  if (m.method === "Network.requestWillBeSent" && m.params.request.url.startsWith(BASE)) requests.push(`${m.params.request.method} ${m.params.request.url.slice(BASE.length)}`);
});
const theme = (dark) => b.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: dark ? "dark" : "light" }] });
let n = stage === "backup" ? 0 : 20;
let kitText = "";
/** Both themes of what's on screen now, and its text. */
async function shot(name) {
  n++;
  const id = `t016-${String(n).padStart(2, "0")}-${name}`;
  await theme(false);
  await sleep(300);
  await b.shot(join(EV, id + "-light.png"));
  await theme(true);
  await sleep(300);
  await b.shot(join(EV, id + "-dark.png"));
  await theme(false);
  const text = await b.text();
  writeFileSync(join(EV, "text", id + ".txt"), text);
  if (kitText) check(`${id}: the kit isn't in the page's text`, !text.includes(kitText.slice(-9)));
  log("shot", id);
  return text;
}
const visible = (sel) => `[...document.querySelectorAll(${JSON.stringify(sel)})].some(e => e.offsetParent !== null)`;
const buttonEnabled = (t) => `[...document.querySelectorAll("button")].some(e => e.offsetParent !== null && e.innerText.trim() === ${JSON.stringify(t)} && !e.disabled)`;

try {
  await b.goto(BASE + "/");
  if (!(await b.eval(`!!document.querySelector("input[type=password]")`))) await b.clickText("Sign in").catch(() => {});
  await thunderLogin(b);
  await b.waitFor(`location.host === "localhost:8088"`, 60000);
  await b.waitText("Signed in as", 60000);

  if (stage === "backup") {
    await b.goto(BASE + "/platform");
    await b.waitText("Serendip's own backup");
    let t = await shot("platform-page");
    check("the Platform page says Serendip was never backed up", t.includes("Never backed up"));

    await b.goto(BASE + "/platform/backup");
    await b.waitText("Not set up");
    t = await shot("backup-not-set-up");
    check("the page says who can read every Secret", t.includes("can read every Secret"));

    await b.waitFor(buttonEnabled("Set up platform backups"));
    await b.clickText("Set up platform backups");
    await b.waitText("Recommended: every day at 03:00, keeping 7");
    await b.fill("#pb-vault", VAULT);
    await b.fill("#pb-zone", "UTC");
    t = await shot("policy-form");
    check("the outage is shown before the schedule is turned on", t.includes("sign-in and Secrets stop") && t.includes("hasn't been measured on this machine yet"));
    await b.clickText("Save schedule");
    await b.waitText("Every day at 03:00 (UTC)", 30000);
    await b.waitFor(buttonEnabled("Make recovery kit"));
    t = await shot("policy-saved");
    check("Back up now waits for the kit", t.includes("Confirm the recovery kit is saved first"));

    await b.clickText("Make recovery kit");
    await b.clickText("Show the kit");
    await b.waitFor(visible("[aria-label='The recovery kit'] pre"));
    kitText = (await b.eval(`document.querySelector("[aria-label='The recovery kit'] pre").innerText`)).trim();
    check("the kit is shown, once", kitText.length > 100);
    check("the kit isn't in the request box", !(await b.eval(`[...document.querySelectorAll(".api-eq")].map(e => e.innerText).join(" ")`)).includes(kitText.slice(-9)));
    // For the record only: the kit's text is swapped out before its picture
    // and put back after. (Injected CSS doesn't work: the CSP refuses it.)
    const kitNode = `document.querySelector("[aria-label='The recovery kit'] pre").firstChild`;
    await b.eval(`(${kitNode}.nodeValue = "(the kit is left out of the record)", true)`);
    check("the kit is hidden before its picture", !(await b.text()).includes(kitText.slice(-9)));
    await shot("kit-shown");
    await b.eval(`(${kitNode}.nodeValue = ${JSON.stringify(kitText)}, true)`);
    await b.fill("#pb-kit-last", kitText.slice(-9));
    await b.clickText("Confirm it's saved");
    await b.waitFor(`!document.querySelector("[aria-label='The recovery kit']")`, 30000);
    await b.waitText("confirmed on", 30000);
    t = await shot("kit-saved");
    check("the kit reads saved", t.includes("Saved"));

    await b.waitFor(buttonEnabled("Back up now"), 30000);
    await b.clickText("Back up now");
    await b.waitText("The stop is recorded as an approval");
    t = await shot("back-up-now-confirm");
    check("asking for a backup shows the outage", t.includes("sign-in and Secrets stop"));
    await b.clickText("Back up now");
    await b.waitFor(`location.pathname.startsWith("/platform/backup/")`, 30000);
    const id = await b.eval(`location.pathname.split("/").pop()`);
    log("backup", id);
    await b.waitText("Copying, sign-in and Secrets stopped", 120000).then(() => shot("backup-copying")).catch(() => log("the copying phase wasn't seen"));
    await b.waitFor(`[...document.querySelectorAll("[role=status]")].some(e => /^Good|^Failed/.test(e.innerText.trim()))`, 300000);
    t = await shot("backup-detail");
    check("the backup succeeded", /\bGood\b/.test(t) && !t.includes("Failed"), t.match(/Failed[^\n]*/)?.[0] ?? "");
    check("the detail shows the three parts", ["Secrets: the secrets store's files", "Identity: people", "Host: Serendip's store"].every((s) => t.includes(s)));

    await b.goto(BASE + "/platform/backup");
    await b.waitText("platform-");
    t = await shot("backup-list");
    const row = await b.eval(`[...document.querySelectorAll("tbody tr")].map(r => r.innerText).join("\\n")`);
    check("the list shows the stop in seconds and a size", /\d+ s/.test(row) && /MiB|KiB/.test(row), row.replace(/\s+/g, " "));
    check("the availability's last good backup is shown", t.includes("Last good backup"));
    await b.clickText("Change schedule");
    await b.waitText("The last backup here stopped them for");
    await shot("policy-form-measured");
    await b.clickText("Cancel");

    await b.goto(BASE + "/platform/backup/" + id);
    await b.waitFor(buttonEnabled("Delete backup"));
    await b.clickText("Delete backup");
    await b.waitFor(buttonEnabled("Delete platform backup"));
    await shot("delete-confirm");
    await b.clickText("Delete platform backup");
    await b.waitFor(`location.pathname.startsWith("/approvals/")`, 30000);
    await sleep(2000);
    t = await shot("delete-approval");
    check("the delete opens its approval", t.includes("Approval") || t.includes("approval"));

    await b.goto(BASE + "/nodes");
    await b.waitText("Serendip's own backup", 60000);
    await b.eval(`document.getElementById("main").querySelector("[aria-label='Availability per layer']")?.scrollIntoView() || true`);
    t = await shot("nodes-availability");
    writeFileSync(join(EV, "backup-id.txt"), id);
  } else {
    await b.goto(BASE + "/projects");
    await b.waitText("Review the restore", 60000);
    let t = await shot("paused-banner");
    check("the banner says Serendip is paused", t.includes("is paused"));

    await b.clickText("Review the restore");
    await b.waitText("Restore review");
    await b.waitText("when the backup was made");
    t = await shot("review");
    check("the review shows what the backup can't know", t.includes("Access removed, keys revoked"));
    // A volume without a backup has nothing chosen for it: decide later.
    const undecided = await b.eval(`[...document.querySelectorAll("select[id^=pr-vol-]")].filter(s => s.value === "").map(s => s.id)`);
    log("volumes without a backup", JSON.stringify(undecided));
    for (const sel of undecided) await b.fill("#" + sel, "later");
    await b.waitFor(buttonEnabled("Resume Serendip"), 30000);
    await b.clickText("Resume Serendip");
    await b.waitText("can't be undone");
    await shot("resume-confirm");
    await b.clickText("Resume");
    await b.waitFor(`[...document.querySelectorAll("[role=status]")].some(e => e.innerText.trim() === "Resumed")`, 30000);
    t = await shot("resumed");
    check("the review reads resumed, by whom", t.includes("Resumed") && t.includes("by admin"));
    await b.goto(BASE + "/projects");
    await sleep(3000);
    check("the banner is gone after the resume", !(await b.text()).includes("is paused"));
  }
} catch (e) {
  check("walk ran to the end", false, e.message);
  await b.shot(join(EV, `t016-error-${stage}.png`)).catch(() => {});
  writeFileSync(join(EV, "text", `error-${stage}.txt`), await b.text().catch(() => ""));
} finally {
  writeFileSync(join(EV, `requests-${stage}.txt`), requests.join("\n") + "\n");
  await b.close();
}
log(failed.length ? `FAILED: ${failed.join("; ")}` : "all pass");
process.exit(failed.length ? 1 : 0);
