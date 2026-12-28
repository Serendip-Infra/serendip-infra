// Spec 035 T035, criterion 19, by clicks: a custom role made, changed and
// deleted; a default provider changed; a machine's credential revoked; a
// template made, a version published and deleted. Then the same pages as
// someone who may only read. It signs in with API keys, so run it on a
// throwaway serendipd with an empty store, never one in use:
//   SERENDIP_DB_PATH=t.db SERENDIP_ADDR=127.0.0.1:18435 SERENDIP_API_KEYS=<key>:tester,r<key>:reader serendipd
//   KEY=<key> node t035-gaps.mjs <shotsDir> --db=t.db [--base=http://127.0.0.1:18435]
// The store is written once, with python: a joined machine and its
// credential, which only a real machine's agent would otherwise make.
import { execFileSync } from "node:child_process";
import { mkdirSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const dir = process.argv[2], arg = (n) => process.argv.find((a) => a.startsWith(`--${n}=`))?.slice(n.length + 3);
const base = arg("base") ?? "http://127.0.0.1:18435", key = process.env.KEY;
const { launch, sleep } = await import(pathToFileURL(process.env.CDP ?? join(homedir(), ".serendip-t018/cdp.mjs")).href);
mkdirSync(dir, { recursive: true });
const wrong = [], check = (ok, what) => { console.log(ok ? "ok  " : "FAIL", what); if (!ok) wrong.push(what); };
const api = async (method, path, body, as = key) => {
  const r = await fetch(base + path, { method, headers: { Authorization: `Bearer ${as}`, "Content-Type": "application/json" }, ...(body ? { body: JSON.stringify(body) } : {}) });
  const text = await r.text();
  if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${text}`);
  return text ? JSON.parse(text) : undefined;
};
const roles = () => api("GET", "/v1/authorization/roleDefinitions");
const b = await launch({ width: 1366, height: 1000, port: 9400 + Math.floor(Math.random() * 20000) });
const errors = [];
b.on((m) => { if (m.method === "Runtime.exceptionThrown") errors.push(m.params.exceptionDetails.exception?.description?.split("\n")[0]); });
const as = (k) => b.send("Network.setExtraHTTPHeaders", { headers: { Authorization: `Bearer ${k}` } });
const main = "main button, main a, main summary, dialog[open] button, [role=menuitem]";
const click = (text) => b.clickText(text, main);
const inDialog = (text) => b.clickText(text, "dialog[open] button");
const ready = (text) => b.waitFor(`[...document.querySelectorAll("main button, dialog[open] button")].some((x) => x.innerText.trim() === ${JSON.stringify(text)} && !x.disabled)`, 15000);
const closed = () => b.waitFor(`!document.querySelector("dialog[open]")`, 15000);
const more = async (label, item) => {
  await b.waitFor(`!!document.querySelector('button[aria-label=${JSON.stringify(label)}]')`, 15000);
  await b.eval(`document.querySelector('button[aria-label=${JSON.stringify(label)}]').click()`);
  await b.waitFor(`[...document.querySelectorAll("[role=menuitem]")].some((x) => x.innerText.startsWith(${JSON.stringify(item)}) && !x.getAttribute("aria-disabled"))`, 15000);
  await b.clickText(item, "[role=menuitem]");
};
const shots = async (name) => {
  await b.shot(join(dir, name + ".png"));
  await b.send("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
  await sleep(300);
  check(await b.eval(`document.documentElement.scrollWidth <= 390 && [...document.querySelectorAll("dialog[open]")].every((d) => d.scrollWidth <= d.clientWidth)`), `${name}: nothing sideways at 390 px`);
  await b.shot(join(dir, name + "-390.png"));
  await b.send("Emulation.clearDeviceMetricsOverride");
};
const says = (text) => b.eval(`document.body.innerText.includes(${JSON.stringify(text)})`);

try {
  const project = (await api("POST", "/v1/projects", { metadata: { name: "shop" }, spec: {} })).metadata.id;
  const node = (await api("POST", "/v1/nodes", { metadata: { name: "attic" }, spec: {} })).metadata.id;
  await api("POST", "/v1/providers", { metadata: { name: "other-gateway" }, spec: { capabilities: ["gateway"], summary: "Another one" } });
  const gateway = (await api("GET", "/v1/capabilities")).find((c) => c.metadata.name === "gateway");
  await api("PUT", `/v1/capabilities/${gateway.metadata.id}`, { ...gateway, spec: { ...gateway.spec, providers: [...gateway.spec.providers, "other-gateway"] } });
  execFileSync("python", ["-c", `import sqlite3,sys
c=sqlite3.connect(sys.argv[1],timeout=10)
c.execute("UPDATE resources SET status=json_set(status,'$.phase','Joined') WHERE id=?",(sys.argv[2],))
c.execute("INSERT INTO node_credentials(token_hash,node_id,issued_at) VALUES('t035',?,'2026-12-28T00:00:00Z')",(sys.argv[2],))
c.commit()`, arg("db"), node]);

  await as(key);
  await b.goto(base + "/access");
  await click("Roles, and what each allows");
  await ready("New role");
  await click("New role");
  await b.waitFor(`document.querySelectorAll("#role-add-0 option").length > 50 && document.querySelectorAll("dialog[open] input[type=checkbox]").length === 1`, 15000);
  await b.fill("#role-name", "Shop helper");
  const reader = (await roles()).find((r) => r.spec.roleName === "Reader").metadata.id;
  const choose = (id, v) => b.eval(`(() => { const e = document.querySelector(${JSON.stringify(id)}); Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value").set.call(e, ${JSON.stringify(v)}); e.dispatchEvent(new Event("change", { bubbles: true })); })()`);
  await choose("#role-from", reader);
  await choose("#role-add-0", "serendip/components/write");
  await b.eval(`document.querySelector("dialog[open] input[type=checkbox]").click()`);
  await shots("role-new");
  await inDialog("Make role");
  await closed();
  const made = (await roles()).find((r) => r.spec.roleName === "Shop helper");
  check(made?.spec.permissions[0].actions.join() === "*/read,serendip/components/write" && made.spec.assignableScopes[0].id === project, "a role is made from Reader, for one project");

  await b.waitFor(`!!document.querySelector('button[aria-label="More for Shop helper"]')`, 15000);
  await shots("roles");
  await more("More for Shop helper", "Change role");
  await b.waitFor(`!!document.querySelector("#role-not-0")`, 15000);
  await b.fill("#role-not-0", "serendip/components/logs/read\nserendip/components/traces/read\nserendip/secrets/read");
  await shots("role-change");
  await inDialog("Save role");
  await closed();
  const changed = await api("GET", `/v1/authorization/roleDefinitions/${made.metadata.id}`);
  check(changed.spec.permissions[0].notActions.includes("serendip/secrets/read") && changed.metadata.id === made.metadata.id, "it's changed, and stays the same role");

  const given = await api("POST", "/v1/authorization/roleAssignments", { metadata: {}, spec: { principal: { type: "person", id: "someone" }, roleDefinitionId: made.metadata.id, scope: { kind: "Project", id: project } } });
  await more("More for Shop helper", "Delete role");
  await ready("Delete role");
  await inDialog("Delete role");
  await b.waitText("still assigned", 15000);
  check(true, "one that someone has isn't deleted, and says so");
  await inDialog("Cancel");
  await api("DELETE", `/v1/authorization/roleAssignments/${given.metadata.id}`);
  await more("More for Shop helper", "Delete role");
  await ready("Delete role");
  await inDialog("Delete role");
  await closed();
  check(!(await roles()).some((r) => r.metadata.id === made.metadata.id), "then it is");

  await b.goto(base + "/packages");
  await b.waitText("Default providers", 15000);
  await ready("Change");
  await b.eval(`document.querySelector("#pkgs-defaults").scrollIntoView()`);
  await shots("defaults");
  await b.eval(`document.querySelector('button[aria-label="Change the default for Gateway"]').click()`);
  await shots("default-change");
  await inDialog("Change default");
  await closed();
  check((await api("GET", "/v1/capabilities/gateway/default")).provider === "other-gateway", "the gateway's default provider is changed");

  await b.goto(`${base}/nodes/${node}`);
  await more("More", "Revoke credential");
  await shots("revoke");
  await inDialog("Revoke credential");
  await closed();
  await b.waitText("Credential revoked", 5000);
  check((await api("POST", `/v1/nodes/${node}/revokeCredential`)).revoked === false, "the machine's credential is revoked");

  await b.goto(base + "/templates");
  await ready("New template");
  await click("New template");
  await b.fill("#template-name", "web-app");
  await shots("template-new");
  await inDialog("Make template");
  await ready("Publish version");
  const template = (await b.eval("location.pathname")).split("/").pop();
  for (const label of ["1.0", "1.1"]) {
    await ready("Publish version");
    await click("Publish version");
    await b.fill("#version-label", label);
    if (label === "1.0") await shots("publish");
    await inDialog("Publish version");
    await closed();
  }
  check((await api("GET", `/v1/templates/${template}/versions`)).map((v) => v.spec.version).join() === "1.0,1.1", "two versions are published, the example as it stands");
  await more("More for version 1.0", "Delete version");
  await ready("Delete version");
  await inDialog("Delete version");
  await closed();
  check((await api("GET", `/v1/templates/${template}/versions`)).map((v) => v.spec.version).join() === "1.1", "one is deleted");
  await shots("template");

  // The same pages, for someone who may only read.
  const mine = (await api("GET", "/v1/authorization/roleAssignments")).filter((a) => a.spec.principal.id === "reader");
  const at = {};
  await api("POST", "/v1/authorization/roleAssignments", { metadata: {}, spec: { principal: { type: "apiKey", id: "reader" }, roleDefinitionId: reader, scope: at } });
  for (const a of mine) await api("DELETE", `/v1/authorization/roleAssignments/${a.metadata.id}`);
  await as("r" + key);
  await b.goto(base + "/access");
  await click("Roles, and what each allows");
  await b.waitText("Your roles here don't allow making a role.", 15000);
  await b.goto(base + "/packages");
  await b.waitText("Your roles don't allow changing it.", 15000);
  await b.goto(`${base}/nodes/${node}`);
  await b.waitFor(`!!document.querySelector('button[aria-label="More"]')`, 15000);
  await sleep(1000);
  await b.eval(`document.querySelector('button[aria-label="More"]').click()`);
  check(await b.eval(`[...document.querySelectorAll("[role=menuitem]")].find((x) => x.innerText.startsWith("Revoke credential"))?.innerText.includes("don't allow this")`), "a Reader can't revoke, and is told why");
  await b.goto(`${base}/templates/${template}`);
  await b.waitText("Your roles don't allow publishing a version.", 15000);
  check(!(await says("Something went wrong")), "a Reader sees each reason, on every page");
  check(errors.length === 0, `no errors in the browser${errors.length ? ": " + errors.join(" | ") : ""}`);
} catch (e) {
  wrong.push(e.message);
  console.log("ERR ", e.message);
  await b.shot(join(dir, "error.png")).catch(() => {});
} finally {
  await b.close();
}
console.log(wrong.length ? `${wrong.length} wrong` : "all good");
process.exit(wrong.length ? 1 : 0);
