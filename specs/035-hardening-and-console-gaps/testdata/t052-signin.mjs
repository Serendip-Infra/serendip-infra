// Spec 035 T051 and T052: one sign-in page and the theme choice, in a real browser.
//   node t052-signin.mjs CDP.mjs BASE SHOTS [ARGS]  (CDP.mjs: launch and thunderLogin; BASE: the console's address;
// more arguments go to the browser, such as --host-resolver-rules to try a build another port serves)
import { writeFileSync } from "node:fs";
import { pathToFileURL } from "node:url";
const [cdp, base, shots, ...args] = process.argv.slice(2);
const { launch, thunderLogin, sleep } = await import(pathToFileURL(cdp).href);
const b = await launch({ width: 1366, height: 768, port: 9400 + Math.floor(Math.random() * 20000), args });
let failed = 0;
const check = (what, ok, more = "") => { if (!ok) failed++; console.log(ok ? "PASS" : "FAIL", what, more); };
const shot = async (n) => writeFileSync(`${shots}/${n}.png`, Buffer.from((await b.send("Page.captureScreenshot", { format: "png" })).data, "base64"));
const system = (v) => b.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: v }] });
const form = () => b.waitFor(`location.pathname.startsWith("/gate/signin") && !!document.querySelector("input[type=password]")`, 15000);
const theme = () => b.eval(`JSON.stringify([document.documentElement.dataset.theme ?? "", getComputedStyle(document.body).backgroundColor])`);
const press = (t) => b.eval(`(() => { const e = [...document.querySelectorAll("button")].find((x) => x.textContent.trim() === ${JSON.stringify(t)}); e?.click(); return !!e; })()`);
const person = () => b.eval(`document.querySelector(".person-button").click()`);
const LIGHT = "rgb(255, 255, 255)", DARK = "rgb(22, 28, 35)";

await system("light");
await b.goto(base + "/projects"); await form(); await sleep(700);
const page = await b.eval("document.body.innerText");
check("the console opens on the sign-in form", /Sign in to Serendip/.test(page));
check("without ThunderID's own texts", !/Agent-native|Decentralized|Post-quantum|Logo \(/.test(page), JSON.stringify(page.replace(/\s+/g, " ")));
await shot("signin-light");
await b.eval(`(() => { const i = document.querySelector("input"); i.focus(); return true; })()`);
const order = [];
for (let i = 0; i < 4; i++) {
  order.push(await b.eval(`document.activeElement.getAttribute("type") + ":" + (document.activeElement.innerText || document.activeElement.getAttribute("aria-label") || "")`));
  for (const type of ["keyDown", "keyUp"]) await b.send("Input.dispatchKeyEvent", { type, key: "Tab", code: "Tab", windowsVirtualKeyCode: 9 });
}
check("by keyboard: name, password, its eye, the button", /^text/.test(order[0]) && /^password/.test(order[1]) && /Sign in/.test(order[3]), JSON.stringify(order));
await b.send("Emulation.setDeviceMetricsOverride", { width: 390, height: 700, deviceScaleFactor: 1, mobile: false }); await sleep(300);
check("390 px: nothing sideways", await b.eval("document.documentElement.scrollWidth <= innerWidth")); await shot("signin-390");
await b.send("Emulation.clearDeviceMetricsOverride"); await system("dark"); await sleep(400);
check("dark by the computer's setting", (await b.eval(`document.documentElement.getAttribute("data-color-scheme")`)) === "dark"); await shot("signin-dark");
await system("light");

await thunderLogin(b); await b.waitFor(`location.pathname === "/projects"`, 15000);
check("lands where the person was going", true);
await b.goto(base + "/projects"); await b.waitFor(`!!document.querySelector(".person-button")`); await sleep(500);
check("the computer's setting at first", (await theme()) === JSON.stringify(["", LIGHT]), await theme());
await person(); await sleep(200); await shot("person"); await press("Dark"); await sleep(100);
check("Dark, over a light computer", (await theme()) === JSON.stringify(["dark", DARK]), await theme());
await b.send("Page.addScriptToEvaluateOnNewDocument", { source: `requestAnimationFrame(function f() { if (document.body) { (window.__seen ??= []).push(getComputedStyle(document.documentElement).getPropertyValue("--surface-page").trim()); } if ((window.__seen ?? []).length < 40) requestAnimationFrame(f); });` });
await b.goto(base + "/projects"); await b.waitFor(`!!document.querySelector(".person-button") && window.__seen?.length > 20`);
const seen = JSON.parse(await b.eval("JSON.stringify([...new Set(window.__seen)])"));
check("holds after a reload, and no frame was light", (await theme()) === JSON.stringify(["dark", DARK]) && seen.length === 1, JSON.stringify(seen)); await shot("console-dark");
await system("dark"); await person(); await press("Light"); await sleep(100);
check("Light, over a dark computer", (await theme()) === JSON.stringify(["light", LIGHT]), await theme());
await press("System"); await sleep(100);
check("System follows the computer again", (await theme()) === JSON.stringify(["", DARK]), await theme());
await system("light");

await press("Sign out"); await form(); await sleep(300);
check("signing out ends on the sign-in form", /Sign in to Serendip/.test(await b.eval("document.body.innerText")));
await b.goto(base + "/signin?error=expired"); await b.waitFor(`/not signed in/.test(document.body.innerText)`); await sleep(1500);
check("a failed sign-in says why, and waits", (await b.eval("location.pathname")) === "/signin" && /took too long/.test(await b.eval("document.body.innerText"))); await shot("failed");
await b.eval(`document.querySelector("a.button").click()`); await form();
check("Try again opens the form", true);
await b.close(); console.log("failures:", failed); process.exit(failed ? 1 : 0);
