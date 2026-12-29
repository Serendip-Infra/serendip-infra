// Spec 040 T016: criteria 1 to 7 through the console's own pages, as an administrator and as the person they add.
//   python up.py WORKDIR && cd WORKDIR && node <here>/walk.mjs [--shots]
// Never on a cluster in use: it gives the administrator a new password. It takes away the person, group and project it makes.
import * as L from "./lib.mjs"; const { sleep, check, api, O } = L;
const shots = process.argv.includes("--shots");
const n = "ana" + Date.now().toString(36).slice(-4), grp = "Developers " + n;
const pj = await api("POST", "/v1/projects", { metadata: { name: "shop-" + n } }); check("a project", pj.s === 201, pj);
const pid = pj.b.metadata.id;
const secrets = [];
const A = await L.browser(9341), P = await L.browser(9342);
const act = (b, name) => b.eval(`(() => { const d = document.querySelector("dialog[open]") ?? document; const e = [...d.querySelectorAll("button, a, [role=menuitem]")].filter((x) => x.checkVisibility()).find((x) => x.innerText.trim() === ${JSON.stringify(name)} || x.getAttribute("aria-label") === ${JSON.stringify(name)}); if (!e) return "none"; if (e.disabled || e.getAttribute("aria-disabled") === "true") return "disabled"; e.click(); return "ok"; })()`);
const press = async (b, name) => { let r; for (let i = 0; i < 60; i++) { r = await act(b, name); if (r === "ok") { await sleep(250); return; } await sleep(200); } throw new Error(`${name}: ${r} at ${await b.url()}: ${(await b.text()).slice(-700)}`); };
const field = (label) => `(() => { const d = document.querySelector("dialog[open]") ?? document; const l = [...d.querySelectorAll("label")].find((x) => x.innerText.trim().startsWith(${JSON.stringify(label)})); return l && (l.control ?? d.querySelector("#" + l.htmlFor)); })()`;
const set = async (b, label, v) => { await b.waitFor(`!!${field(label)}`, 10000); if (typeof v === "object") await b.waitFor(`[...${field(label)}.options].some((o) => o.text === ${JSON.stringify(v.pick)})`, 15000);
  await b.eval(`(() => { const e = ${field(label)}; const v = ${typeof v === "object" ? `[...e.options].find((o) => o.text === ${JSON.stringify(v.pick)}).value` : JSON.stringify(v)}; Object.getOwnPropertyDescriptor(Object.getPrototypeOf(e), "value").set.call(e, v); e.dispatchEvent(new Event("input", { bubbles: true })); e.dispatchEvent(new Event("change", { bubbles: true })); })()`); await sleep(150); };
const says = (b, t, ms = 12000) => b.waitText(t, ms).then(() => true, () => false);
const go = (b, p) => b.goto(O + p);
const shot = async (b, name) => { if (shots) { await sleep(400); await b.shot(`shots/${name}.png`); } };
const link = async (b) => { await b.waitFor(`/https?:\\/\\/\\S+inviteToken=/.test(document.body.innerText)`, 15000); const u = (await b.text()).match(/https?:\/\/\S+inviteToken=\S+/)[0]; secrets.push(new URL(u).searchParams.get("inviteToken")); return u; };
const call = (b, m, p, body) => b.eval(`fetch(${JSON.stringify(p)}, { method: ${JSON.stringify(m)}, headers: { "X-Serendip-Csrf": "1", "Content-Type": "application/json" }${body ? `, body: ${JSON.stringify(JSON.stringify(body))}` : ""} }).then((r) => r.status)`);
const opens = async (b, u) => { await b.goto(u); await sleep(2000); return b.eval(`document.querySelectorAll("input[type=password]").length > 0`); };
let person;
try {
  if (!L.facts.admin) { // the administrator's password there is nobody's: choose one with a link
    const me = (await api("GET", "/v1/people?q=admin")).b.items.find((x) => x.username === "admin").id, p = L.pw();
    await L.choose(P, (await api("POST", `/v1/people/${me}/passwordLink`)).b.url, p); await P.waitText("Your password is set", 15000); L.save({ admin: p }); await sleep(1500);
  }
  check("the administrator is in", await L.signIn(A, "admin", L.facts.admin, "/people"));
  // 1
  await press(A, "Add person"); await set(A, "Username", n); await set(A, "Name", "Ana Perera"); await set(A, "Email", n + "@example.com");
  await set(A, "Role", { pick: "Contributor" }); await set(A, "Where", { pick: "shop-" + n }); await shot(A, "add");
  await press(A, "Add and make the link"); let u = await link(A);
  check("the page's address and storage have no link", !(await A.url()).includes("invite") && !(await A.eval("JSON.stringify([{...sessionStorage},{...localStorage}])")).includes(secrets[0]));
  const pw1 = L.pw(); secrets.push(pw1); await L.choose(P, u, pw1);
  check("1: she's told that the password is set", await says(P, "Your password is set")); await shot(P, "set"); await sleep(1500);
  check("1: she signs in", await L.signIn(P, n, pw1, "/"));
  check("1: with the role's access", (await call(P, "GET", "/v1/projects/" + pid)) === 200 && (await call(P, "GET", "/v1/people")) === 403);
  // 2
  check("2: the used link is refused", !(await opens(P, u)));
  person = (await api("GET", "/v1/people?q=" + n)).b.items[0].id;
  await go(A, "/people/" + person); await press(A, "Reset password"); await press(A, "Make the link"); const u1 = await link(A); await press(A, "Done");
  await press(A, "Reset password"); await press(A, "Make the link"); const u2 = await link(A); await press(A, "Done");
  check("2: an earlier link is refused, the newer one opens", !(await opens(P, u1)) && (await opens(P, u2)));
  // 4
  await go(P, "/"); await go(A, "/people/" + person); await says(A, "Contributor"); await shot(A, "person");
  await press(A, "Block"); await shot(A, "block"); await press(A, "Block"); check("4: the page says blocked", await says(A, "Unblock"));
  check("4: her next request is refused", (await call(P, "GET", "/v1/projects")) === 401); await sleep(300);
  check("4: she can't sign in", !(await L.signIn(P, n, pw1, "/projects"))); await shot(P, "blocked");
  await press(A, "Unblock"); await sleep(400); if ((await A.eval(`!!document.querySelector("dialog[open]")`))) await press(A, "Unblock"); await sleep(1500);
  check("4: unblocked, the same access", (await L.signIn(P, n, pw1, "/")) && (await call(P, "GET", "/v1/projects/" + pid)) === 200);
  // 5
  await press(A, "More"); await press(A, "Sign out everywhere"); await press(A, "Sign out everywhere"); await sleep(1000);
  check("5: signed out everywhere", (await call(P, "GET", "/v1/projects")) === 401); await sleep(1500);
  check("5: signing in again works", (await L.signIn(P, n, pw1, "/")) && (await call(P, "GET", "/v1/projects/" + pid)) === 200);
  // 3
  await go(A, "/people/" + person); await A.waitText("Contributor", 10000); await press(A, "Remove"); await press(A, "Remove access");
  check("3: with no role she sees nothing", await (async () => { for (let i = 0; i < 20; i++) { if ((await call(P, "GET", "/v1/projects/" + pid)) === 403) return true; await sleep(300); } return false; })());
  check("3: and changes nothing", (await call(P, "POST", "/v1/projects", { metadata: { name: "x" + n } })) === 403);
  await go(P, "/account"); check("3: her account still opens", await says(P, "Change password")); await shot(P, "account-none");
  // 7
  await go(A, "/groups"); await press(A, "New group"); await set(A, "Name", grp); await press(A, "Create group"); await A.waitText(grp, 8000);
  await press(A, "Give a role"); await set(A, "Role", { pick: "Contributor" }); await set(A, "Where", { pick: "shop-" + n }); await shot(A, "group-role"); await press(A, "Give role"); await says(A, "shop-" + n);
  await press(A, "Add people"); await A.waitFor(`[...document.querySelectorAll("dialog[open] label")].some((l) => l.innerText.includes(${JSON.stringify(n)}))`, 10000);
  await A.eval(`[...document.querySelectorAll("dialog[open] label")].find((l) => l.innerText.includes(${JSON.stringify(n)})).click()`); await shot(A, "group-add"); await press(A, "Add"); await sleep(1200); await shot(A, "group");
  check("7: the group's role reaches her at once", (await call(P, "GET", "/v1/projects/" + pid)) === 200);
  await go(P, "/account"); check("7: her account says through which group", await says(P, "Through " + grp)); await shot(P, "account");
  await press(A, "Take out " + n); await shot(A, "group-out"); await press(A, "Take out"); await sleep(1000);
  check("7: taken out, it's gone from her next request", (await call(P, "GET", "/v1/projects/" + pid)) === 403);
  // her own password
  await go(P, "/account"); await press(P, "Change password"); await sleep(1500);
  await L.cdp.thunderLogin(P, n, pw1); await says(P, "The same again", 15000);
  const pw2 = L.pw(); secrets.push(pw2); await set(P, "New password", pw2); await set(P, "The same again", pw2);
  check("account: the request shown hides the password", !(await P.text()).includes(pw2)); await press(P, "Change password");
  check("account: it's changed", await says(P, "Your password is changed")); await shot(P, "changed"); await sleep(1500);
  check("account: the new one works", await L.signIn(P, n, pw2, "/"));
  // 6
  await go(A, "/people/" + person); await press(A, "Give a role"); await set(A, "Role", { pick: "Reader" }); await set(A, "Where", { pick: "shop-" + n }); await press(A, "Give role"); await sleep(1200);
  await press(A, "More"); await press(A, "Remove person"); await set(A, "Type " + n, n); await shot(A, "remove"); await press(A, "Remove person");
  await A.waitFor(`location.pathname === "/people"`, 40000);
  const left = (await api("GET", "/v1/authorization/roleAssignments")).b.filter((x) => x.spec.principal.id === person).length;
  check("6: she's gone, and so is her role", (await api("GET", "/v1/people/" + person)).s === 404 && left === 0, left);
  check("6: her requests are refused", (await call(P, "GET", "/v1/projects")) === 401);
  const ap = (await api("GET", "/v1/approvals?limit=20")).b; check("6: an Approval has it", JSON.stringify(ap).includes(person));
  await go(A, "/activity"); check("6: Activity names her", await says(A, n)); await shot(A, "activity");
  const all = JSON.stringify([ap, (await api("GET", "/v1/activity?limit=200")).b]) + (await import("node:fs")).readFileSync("serendipd.log", "utf8");
  check("17: no password or link in Activity, approvals or the log", !secrets.some((x) => all.includes(x)));
} catch (e) { check("stopped", false, String(e)); await A.shot("shots/stop-a.png"); await P.shot("shots/stop-p.png"); }
finally { await A.close(); await P.close(); }
const g = (await api("GET", "/v1/groups?q=" + encodeURIComponent(grp))).b?.items?.[0]; if (g) await api("DELETE", "/v1/groups/" + g.id); if (person) await api("DELETE", "/v1/people/" + person); await api("DELETE", "/v1/projects/" + pid);
console.log(L.failed() ? L.failed() + " FAILED" : "all passed"); process.exit(L.failed() ? 1 : 0);
