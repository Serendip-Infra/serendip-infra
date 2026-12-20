// Spec 032 T014: the vault page's "What's in the vault" in a real browser, on
// the second install that t014-live.py leaves with T014_KEEP=1. The Project
// is deleted as if by mistake, and its backups are found and added to
// another one. Run: node specs/032-storage/testdata/t014-walk.mjs
import { launch, thunderLogin, sleep } from "file:///C:/Users/malit/.serendip-t018/cdp.mjs";
import { execFileSync } from "node:child_process";
import { readFileSync, writeFileSync, appendFileSync } from "node:fs";

const EV = "D:/serendip-infra/specs/032-storage/testdata", STATE = "D:/t014/two", BASE = "http://localhost:8094", LOG = "D:/t014/walk.log";
const env = { ...process.env, SERENDIP_SERVER: BASE, SERENDIP_CONFIG_DIR: STATE + "/cli", SERENDIP_API_KEY: readFileSync(STATE + "/api-keys.env", "utf8").trim().split("=")[1] };
const run = (bin, args) => execFileSync(bin, args, { encoding: "utf8", env, stdio: ["ignore", "pipe", "pipe"] });
const get = (...a) => JSON.parse(run("D:/t014/serendip.exe", [...a, "--json"]));
writeFileSync(LOG, "");
const log = (...m) => { const s = `${new Date().toISOString().slice(11, 19)} ${m.join(" ")}`; console.log(s); appendFileSync(LOG, s + "\n"); };
let failed = 0;
const check = (what, ok, detail = "") => { if (!ok) failed++; log(ok ? "PASS" : "FAIL", what, detail); };
const password = Buffer.from(run("kubectl", ["--kubeconfig", STATE + "/kubeconfig", "-n", "serendip-identity", "get", "secret", "serendip-identity-admin", "-o", "jsonpath={.data.password}"]), "base64").toString();

const b = await launch({ width: 1280, height: 1700 });
const errors = [];
b.on((m) => { if (m.method === "Runtime.exceptionThrown") errors.push(m.params.exceptionDetails.exception?.description ?? m.params.exceptionDetails.text); });
let n = 0;
const shot = async (name) => { await sleep(600); const f = `t014-${String(++n).padStart(2, "0")}-${name}.png`; await b.shot(`${EV}/${f}`); log("shot", f); };
const press = async (text) => {
  const find = `[...document.querySelectorAll("button")].find((e) => e.innerText.trim() === ${JSON.stringify(text)} && !e.disabled)`;
  await b.waitFor(`!!${find}`, 60000);
  await b.eval(`(${find}.click(), true)`);
};
try {
  const old = get("projects", "list").find((p) => p.metadata.name === "recovered");
  const vault = get("backup", "vault", "list").find((v) => v.metadata.name === "offsite");
  if (old) run("D:/t014/serendip.exe", ["projects", "delete", old.metadata.id, "--cascade"]);
  writeFileSync("D:/t014/doc.json", JSON.stringify({ metadata: { name: "after-a-mistake" }, spec: {} }));
  const project = JSON.parse(run("D:/t014/serendip.exe", ["projects", "create", "--file", "D:/t014/doc.json", "--json"])).metadata.id;
  check("the deleted Project's backups have no record", get("backup", "list").length === 0);

  await b.goto(BASE + "/");
  await thunderLogin(b, "admin", password);
  await b.waitFor(`location.host === "localhost:8094"`, 10000).catch(() => thunderLogin(b, "admin", password));
  await b.waitFor(`location.host === "localhost:8094"`, 30000);
  await b.goto(`${BASE}/volumes/vaults/${vault.metadata.id}`);
  await b.waitText("What's in the vault", 30000);
  await press("Look again");
  await b.waitText("Looking through the vault", 20000);
  await b.waitText("0 of 1", 180000);
  const seen = await b.text();
  check("both volumes are named", seen.includes("shop / storefront / uploads, production, volume data at /data") && seen.includes("recovered / shop-again / files, live, volume data at /data"));
  await shot("vault-found");
  await press("Add to a Project");
  await b.waitFor(`document.querySelectorAll("input[type=checkbox]").length === 2`, 10000);
  await b.eval(`(document.querySelectorAll("input[type=checkbox]").forEach((e) => e.click()), true)`);
  await b.waitFor(`!!document.querySelector("#vault-project option[value='${project}']")`, 30000);
  await b.fill("#vault-project", project);
  await shot("vault-add");
  await press("Add to the Project");
  await b.waitFor(`document.body.innerText.split("All of them").length === 3`, 180000);
  await shot("vault-added");
  const points = get("backup", "list");
  check("both are recorded in the Project", points.length === 2 && points.every((p) => p.metadata.ownerRefs[0].id === project));
  await b.goto(`${BASE}/volumes/backups/${points[0].metadata.id}`);
  await b.waitText("Came from", 30000);
  check("a found backup claims nothing it can't know", (await b.text()).includes("Not recorded in the vault"));
  await shot("backup-found");
  await b.send("Emulation.setDeviceMetricsOverride", { width: 390, height: 1900, deviceScaleFactor: 1, mobile: true });
  await b.goto(`${BASE}/volumes/vaults/${vault.metadata.id}`);
  await b.waitText("All of them", 30000);
  await shot("vault-narrow");
  check("a narrow page doesn't scroll sideways", await b.eval("document.documentElement.scrollWidth <= 390"));
} catch (e) {
  failed++;
  log("STOPPED", e.stack ?? e);
  await shot("stopped").catch(() => {});
} finally {
  check("no page threw", errors.length === 0, errors.join(" | ").slice(0, 600));
  await b.close();
  log(failed ? `FAILED: ${failed}` : "ALL PASSED");
}
process.exit(failed ? 1 : 0);
