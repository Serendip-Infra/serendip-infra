// Spec 032 T013 by eye: drive the new console on kind (serendip-t018), every
// storage flow by clicking, a screenshot at each step. The new build is
// served on :8098 in front of the dev serendipd. The CLI only seeds what
// isn't T013's (Secrets, Project, Environments, Application, Component) and
// looks at the result. No screenshot is taken while the key shows.
// Run: node D:/t013/walk.mjs
import { launch, thunderLogin, sleep } from "file:///C:/Users/malit/.serendip-t018/cdp.mjs";
import { execFileSync } from "node:child_process";
import { readFileSync, writeFileSync, appendFileSync, rmSync } from "node:fs";

const EV = "D:/serendip-infra/specs/032-storage/testdata";
const BASE = "http://localhost:8098";
const CLI = "D:/t012/serendip3.exe";
const LOG = "D:/t013/walk.log";
const STORE = "http://192.168.56.1:3900";
const TAG = "t013-" + Math.random().toString(16).slice(2, 8);
const G = Object.fromEntries(readFileSync("D:/t013/garage.env", "utf8").trim().split("\n").map((l) => l.split("=")));
writeFileSync(LOG, "");
const log = (...m) => { const s = `${new Date().toISOString().slice(11, 19)} ${m.join(" ")}`; console.log(s); appendFileSync(LOG, s + "\n"); };
let failed = 0;
const check = (what, ok, detail = "") => { if (!ok) failed++; log(ok ? "PASS" : "FAIL", what, detail); };
const run = (bin, args) => execFileSync(bin, args, { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });
const cli = (...a) => run(CLI, a);
const tryCli = (...a) => { try { return cli(...a); } catch { return undefined; } };
const get = (...a) => JSON.parse(cli(...a, "--json"));
function create(kind, name, owner, spec = {}) {
  writeFileSync("D:/t013/doc.json", JSON.stringify({ metadata: { name, ...(owner ? { ownerRefs: [{ kind: owner[0], id: owner[1] }] } : {}) }, spec }));
  return JSON.parse(cli(kind, "create", "--file", "D:/t013/doc.json", "--json")).metadata.id;
}
async function until(what, f, limit = 300) {
  const end = Date.now() + limit * 1000;
  while (Date.now() < end) { const v = f(); if (v) return v; await sleep(1000); }
  throw new Error("not reached: " + what);
}
const cond = (o, t) => o.status.conditions?.find((c) => c.type === t);
const kube = (...a) => run("kubectl", ["--context", "kind-serendip-t018", ...a]);
const secrets = [];
function secret(name, value) {
  const id = create("secrets", `${TAG}-${name}`, undefined, { path: `${TAG}/${name}` });
  secrets.push(id);
  writeFileSync("D:/t013/value.json", JSON.stringify({ value }));
  try { cli("secrets", "value", "set", id, "--data", "@D:/t013/value.json"); } finally { rmSync("D:/t013/value.json"); }
  return id;
}

const b = await launch({ width: 1280, height: 1900 });
const urls = [], errors = [];
b.on((m) => {
  if (m.method === "Network.requestWillBeSent") urls.push(`${m.params.request.method} ${m.params.request.url}`);
  if (m.method === "Runtime.exceptionThrown") errors.push(m.params.exceptionDetails.exception?.description ?? m.params.exceptionDetails.text);
});
let n = 0;
async function shot(name) {
  await sleep(600);
  const f = `t013-${String(++n).padStart(2, "0")}-${name}`;
  await b.shot(`${EV}/${f}.png`);
  writeFileSync(`D:/t013/text/${f}.txt`, await b.text());
  log("shot", f);
}
const go = async (path, wait) => { await b.goto(BASE + path); await b.waitText(wait, 30000); };
// Waits for an enabled button and clicks it; in a panel when one's named.
async function press(text, panel) {
  const root = panel ? `document.querySelector('[role=group][aria-label=${JSON.stringify(panel)}]')` : "document";
  const find = `[...(${root}?.querySelectorAll("button, a.button") ?? [])].find((e) => e.innerText.trim() === ${JSON.stringify(text)} && !e.disabled)`;
  await b.waitFor(`!!${find}`, 60000);
  await b.eval(`(${find}.click(), true)`);
}
const nth = async (text, i) => {
  const all = `[...document.querySelectorAll("button")].filter((e) => e.innerText.trim() === ${JSON.stringify(text)} && !e.disabled)`;
  await b.waitFor(`${all}.length > 0`, 30000);
  await b.eval(`(${all}.at(${i}).click(), true)`);
};
const radio = (text) => b.eval(`(() => { const l = [...document.querySelectorAll("label")].find((e) => e.innerText.trim().startsWith(${JSON.stringify(text)})); l.querySelector("input").click(); return true; })()`);
const has = async (t) => (await b.text()).includes(t);
const pick = async (sel, value) => { await b.waitFor(`!!document.querySelector(${JSON.stringify(`${sel} option[value='${value}']`)})`, 30000); await b.fill(sel, value); };

let proj, vault, key;
const sh = (ns, cmd) => {
  const pods = JSON.parse(kube("get", "pods", "-n", ns, "-o", "json")).items.filter((p) => p.status.phase === "Running" && !p.metadata.deletionTimestamp && !Object.keys(p.metadata.labels ?? {}).some((l) => /^serendip.dev\/(backup|restore)-/.test(l)));
  if (pods.length !== 1) return undefined;
  return kube("exec", "-n", ns, pods[0].metadata.name, "--", "sh", "-c", cmd).trim();
};
const volumeOf = (comp, env) => get("volumes", "list").find((v) => v.spec.component === comp && v.spec.environment === env);

try {
  const access = secret("access", G.GARAGE_DEFAULT_ACCESS_KEY), secretKey = secret("secret", G.GARAGE_DEFAULT_SECRET_KEY);
  proj = create("projects", TAG);
  const dev = create("environments", "dev", ["Project", proj]), copy = create("environments", "copy", ["Project", proj]);
  const app = create("applications", "shop", ["Project", proj]);
  const comp = create("components", "files", ["Application", app], { image: "t010-writer:1", ports: [{ name: "http", port: 80 }] });
  const page = `/applications/${app}/components/${comp}`;

  // Sign in at serendipd's own address; the session cookie is localhost's.
  await b.goto("http://localhost:8088/");
  await thunderLogin(b);
  // ThunderID's page can take the click before it's ready: once more, then.
  await b.waitFor(`location.host === "localhost:8088"`, 10000).catch(() => thunderLogin(b));
  await b.waitFor(`location.host === "localhost:8088"`, 30000);
  log("signed in");

  // 1. A vault and its key.
  await go("/volumes?tab=vaults", "Backup vaults");
  await b.waitText("No backup vault you can see");
  await shot("vaults-empty");
  await press("Create backup vault");
  await b.waitFor(`!!document.querySelector("#vault-name")`);
  await b.fill("#vault-name", TAG);
  await b.fill("#vault-endpoint", STORE);
  await b.fill("#vault-bucket", G.GARAGE_DEFAULT_BUCKET);
  await b.fill("#vault-prefix", TAG);
  await b.fill("#vault-region", "garage");
  await pick("#vault-accessKeySecretId", access);
  await pick("#vault-secretKeySecretId", secretKey);
  await shot("vault-create");
  await press("Create backup vault", "New backup vault");
  await b.waitFor(`/volumes\\/vaults\\/[0-9a-f-]{36}$/.test(location.pathname)`);
  vault = (await b.url()).split("/").pop();
  await b.waitText("Needs an encryption key");
  await press("Create encryption key");
  await press("Show the key", "Create encryption key");
  await b.waitFor(`!!document.querySelector("[aria-label='The encryption key'] pre")`);
  key = await b.eval(`document.querySelector("[aria-label='The encryption key'] pre").innerText.trim()`);
  check("the key is shown once, 13 groups of four", /^([A-Z2-7]{4}-){12}[A-Z2-7]{4}$/.test(key));
  await b.fill("#vault-key-last", "WRONG-WRONG");
  await press("Confirm it's saved", "Confirm the key is saved");
  await b.waitFor(`!!document.querySelector("[aria-label='Confirm the key is saved'] [role=alert], [aria-label='Confirm the key is saved'] .notice")`);
  check("wrong characters are refused", !get("backup", "vault", "get", vault).status.keyConfirmed);
  // A reload forgets the key; the confirmation is still asked for.
  await go(`/volumes/vaults/${vault}`, "Nobody has confirmed they saved the key");
  check("after a reload the key is nowhere on the page", !(await has(key)));
  await b.waitFor(`!!document.querySelector("#vault-key-last")`);
  await shot("vault-key-unconfirmed");
  await b.fill("#vault-key-last", key.slice(-9));
  check("what's typed isn't repeated on the page", !(await has(key.slice(-9))));
  await press("Confirm it's saved", "Confirm the key is saved");
  await b.waitText("that the key is saved outside this cluster");
  await until("the vault is Ready", () => cond(get("backup", "vault", "get", vault), "Ready")?.status === "True", 90);
  await b.waitFor(`document.querySelector("[role=status]").innerText.includes("Ready")`);
  await shot("vault-ready");

  // 2. A volume, declared on the Component.
  await go(`${page}/edit`, "Volumes");
  await press("Add volume");
  await b.fill("input[id^=vol-][id$=-name]", "data");
  await b.fill("input[id^=vol-][id$=-path]", "/data");
  await b.fill("input[id^=vol-][id$=-size]", "256");
  await b.fill("select[id^=vol-][id$=-unit]", "MiB");
  await shot("component-edit");
  await press("Save changes");
  await b.waitText("No Environment has one yet", 30000);
  check("the Component declares it", JSON.stringify(get("components", "get", comp).spec.volumes) === JSON.stringify([{ name: "data", mountPath: "/data", sizeBytes: 1 << 28 }]));
  await shot("component-declared");

  // 3. Deployed, through the console.
  await until("the Component is Ready", () => cond(get("components", "get", comp), "Ready")?.status === "True", 180);
  await go(`${page}?tab=deploy`, "Not deployed");
  await nth("Deploy", -1); // no pipeline: copy, then dev
  await press("Deploy", "Deploy to dev");
  const v = await until("the volume is bound", () => { const x = volumeOf(comp, dev); return x && cond(x, "Bound")?.status === "True" && x; });
  const vol = v.metadata.id;
  const ns = JSON.parse(kube("get", "pvc", "-A", "-o", "json")).items.find((c) => c.metadata.name === v.status.claim).metadata.namespace;
  const dep = v.status.attachedTo;
  await until("the app is Ready", () => cond(get("deployments", "get", dep), "Ready")?.status === "True");
  await b.waitText("Never backed up", 30000);
  await shot("deploy-tab");
  await go(`${page}/deployments/${dep}/configure`, "Volume sizes for dev");
  await b.fill("#vsize-data", "512");
  await b.fill("#vunit-data", "MiB");
  await press("Save changes");
  await b.waitFor(`!!document.querySelector("form [role=alert], .notice")`, 15000);
  await shot("deploy-resize-answer");
  check("a resize this storage can't do is refused in words", !(await has("Someone changed this")) && !get("deployments", "get", dep).spec.overrides?.volumes);

  // 4. Backups, both ways.
  await go("/volumes", "In use");
  await b.waitText("None: the data is on one node");
  await shot("volumes-list");
  await go(`/volumes/${vol}`, "Back up now");
  const points = () => get("backup", "list", "--volume", vol);
  await press("Back up now");
  await b.waitFor(`document.querySelector("#backup-vault")?.value === ${JSON.stringify(vault)}`);
  await shot("backup-now");
  await radio("Stop the app");
  await press("Back up now", "Back up now");
  const first = await until("the first backup settled", () => points().find((p) => p.status.settled && p.status.phase === "Succeeded"), 600);
  check("stopped: consistent, with its outage", first.status.consistent && !!first.status.startedAgainAt);
  await press("Back up now");
  await radio("Keep the app running");
  await press("Back up now", "Back up now");
  await until("the second backup settled", () => points().filter((p) => p.status.settled && p.status.phase === "Succeeded").length === 2, 600);
  await b.waitText("Good, but may be inconsistent");
  await b.waitText("Good, consistent");
  await shot("volume-backed-up");

  // 5. A policy: the recommended one, and only when saved.
  await press("Add backup policy");
  await b.waitText("Recommended: every day at 02:30, keeping 7");
  check("nothing is scheduled before Save", get("backup", "policy", "list").length === 0);
  await radio("Keep the app running");
  await shot("policy-form");
  await press("Save policy", "Add a backup policy");
  const pol = await until("the policy has its next run", () => get("backup", "policy", "list").find((p) => p.status.nextRun), 90);
  check("the recommended schedule", pol.spec.keep === 7 && pol.spec.schedule.frequency === "daily" && pol.spec.schedule.at === "02:30", pol.spec.schedule.timeZone);
  await b.waitText("Next run");
  await b.waitFor(`!document.body.innerText.includes("Not worked out yet")`);
  await shot("policy-saved");
  await press("Change policy");
  await b.fill("#policy-keep", "3");
  await press("Save policy", "Change the backup policy");
  await b.waitText("The newest 3 scheduled backups");
  check("changed: keep 3", get("backup", "policy", "get", pol.metadata.id).spec.keep === 3);

  // 6. Over the volume, as an approval.
  await until("one pod runs", () => sh(ns, "echo since > /data/since-the-backup; echo ok") === "ok", 120);
  await press("Restore a backup");
  await pick("#restore-point", first.metadata.id);
  await shot("restore-over");
  await press("Restore over this volume", "Restore a backup");
  await b.waitFor(`location.pathname.startsWith("/approvals/")`);
  await b.waitText("Backup");
  await shot("restore-approval");
  await until("the restore settled", () => get("volumes", "get", vol).status.restore?.settled, 600);
  check("restored over it", get("volumes", "get", vol).status.restore.phase === "Succeeded" && (await until("the app runs again", () => sh(ns, "ls /data | grep -c since-the-backup || true"), 120)) === "0");
  await go(`/volumes/${vol}`, "Last restore");
  await shot("volume-restored");

  // 7. Into a new volume, which waits for a deploy.
  await go(`/volumes/backups/${first.metadata.id}`, "Restore to a new volume");
  await shot("backup-detail");
  await press("Restore to a new volume");
  await b.waitText("has this volume in dev already");
  await pick("#restore-env", copy);
  await b.waitText("isn't deployed to copy, so the restore waits until it is");
  await shot("restore-new");
  await press("Restore to a new volume", "Restore to a new volume");
  await b.waitFor(`/^\\/volumes\\/[0-9a-f-]{36}$/.test(location.pathname)`);
  await b.waitText("Last restore");
  const vol2 = (await b.url()).split("/").pop();
  await shot("new-volume-waiting");
  await go(`${page}?tab=deploy`, "Not deployed");
  await shot("deploy-tab-restore-waiting");
  await nth("Deploy", 0);
  await press("Deploy", "Deploy to copy");
  await until("the new volume's restore settled", () => get("volumes", "get", vol2).status.restore?.settled, 600);
  check("restored into the new volume", get("volumes", "get", vol2).status.restore.phase === "Succeeded");
  await go(page, "Each Environment");
  await b.waitText("copy");
  await shot("component-volumes");

  // 8. Undeploy keeps the data; the delete erases it.
  await go(`${page}?tab=deploy`, "Undeploy");
  const dep2 = get("volumes", "get", vol2).status.attachedTo;
  await nth("Undeploy", 0);
  await b.waitText("so do its volumes there, with their files");
  await shot("undeploy");
  await b.eval(`(() => { const p = document.querySelector("[role=group][aria-label^='Confirm deleting']"); [...p.querySelectorAll("button")].find((e) => !e.disabled && /undeploy|delete/i.test(e.innerText)).click(); return true; })()`);
  await until("it's undeployed", () => !tryCli("deployments", "get", dep2) && !get("volumes", "get", vol2).status.attachedTo, 180);
  await go("/volumes", "They keep their files");
  await shot("volumes-unattached");
  await go(`${page}?tab=deploy`, "Deploying here attaches them again");
  await shot("deploy-tab-kept");
  await go(`/volumes/${vol2}`, "Unattached");
  await press("Delete volume");
  await b.waitFor(`!!document.querySelector("[role=group][aria-label^='Confirm deleting']")`);
  await shot("volume-delete");
  await b.eval(`(() => { const p = document.querySelector("[role=group][aria-label^='Confirm deleting']"); [...p.querySelectorAll("button")].find((e) => !e.disabled && /delete/i.test(e.innerText)).click(); return true; })()`);
  await until("the volume is gone", () => !tryCli("volumes", "get", vol2), 120);

  // 9. Every backup, one's delete, and what the Component's delete takes.
  await go("/volumes?tab=backups", "Good, consistent");
  await shot("backups-list");
  await go(page, "Delete component");
  await press("Delete component");
  await b.waitText("files are erased");
  await shot("component-delete");
  await go(`/volumes/${vol}`, "Delete policy");
  await b.send("Emulation.setDeviceMetricsOverride", { width: 390, height: 1900, deviceScaleFactor: 1, mobile: true });
  await shot("volume-narrow");
  check("a narrow page doesn't scroll sideways", await b.eval("document.documentElement.scrollWidth <= 390"));
} catch (e) {
  failed++;
  log("STOPPED", e.stack ?? e);
  await shot("stopped").catch(() => {});
} finally {
  check("the console never read a Secret's value", !urls.some((u) => /\/value(\?|$)/.test(u)));
  check("no page threw", errors.length === 0, errors.join(" | ").slice(0, 600));
  await b.close();
  if (proj) tryCli("projects", "delete", proj, "--cascade");
  if (vault) {
    const own = get("backup", "vault", "get", vault).spec.encryptionKeySecretId;
    if (own) secrets.push(own);
    await until("the vault can be deleted", () => tryCli("backup", "vault", "delete", vault) !== undefined, 300).catch((e) => log(String(e)));
  }
  for (const s of secrets) tryCli("secrets", "delete", s);
  log(failed ? `FAILED: ${failed}` : "ALL PASSED");
}
process.exit(failed ? 1 : 0);
