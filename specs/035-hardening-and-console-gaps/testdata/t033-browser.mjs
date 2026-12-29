// Spec 035 T033: a person at the terminal's page, in Chrome with real keys and mouse
// (criterion 14, the console's half). t033-live.py runs it.
//   node t033-browser.mjs BASE PAGE PASSWORD_FILE STAGE [--host=NAME=PORT] [--shots=DIR]
// STAGE: all | noshell | off. --host sends NAME and what's under it, port 443, to a local port.
// Prints one JSON line for each check: [ok, what, more].
import { readFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const args = process.argv.slice(2);
const opt = Object.fromEntries(args.filter((a) => a.startsWith("--")).map((a) => [a.slice(2, a.indexOf("=")), a.slice(a.indexOf("=") + 1)]));
const [base, page, passwordFile, stage] = args.filter((a) => !a.startsWith("--"));
const { launch, thunderLogin, sleep } = await import(pathToFileURL(process.env.CDP ?? join(homedir(), ".serendip-t018/cdp.mjs")).href);
let failed = 0;
const check = (what, ok, more = "") => (ok || failed++, console.log(JSON.stringify([!!ok, what, ok ? "" : more])));

const host = opt.host?.split("=");
const b = await launch({ width: 1366, height: 768, port: 9400 + Math.floor(Math.random() * 20000), args: host ? [`--host-resolver-rules=MAP *.${host[0]}:443 127.0.0.1:${host[1]},MAP ${host[0]}:443 127.0.0.1:${host[1]}`, "--ignore-certificate-errors"] : [] });
const inputs = [];
const protocols = new Set();
let asked = {};
b.on((m) => {
  if (m.method === "Network.requestWillBeSent" && m.params.request.url.endsWith("/input")) inputs.push(JSON.parse(m.params.request.postData));
  if (m.method === "Network.requestWillBeSent" && m.params.request.method === "POST" && /\/(terminals|size)$/.test(m.params.request.url)) asked = JSON.parse(m.params.request.postData);
  if (m.method === "Network.responseReceived" && m.params.response.url.endsWith("/output")) protocols.add(m.params.response.protocol);
});
const mods = { alt: 1, ctrl: 2, shift: 8 };
async function key(k, { with: w = [], code, vk, commands, text } = {}) {
  const modifiers = w.reduce((n, x) => n | mods[x], 0);
  const p = { key: k, code, windowsVirtualKeyCode: vk ?? k.toUpperCase().charCodeAt(0), modifiers };
  await b.send("Input.dispatchKeyEvent", { type: text ? "keyDown" : "rawKeyDown", ...p, ...(text ? { text } : {}), ...(commands ? { commands } : {}) });
  await b.send("Input.dispatchKeyEvent", { type: "keyUp", ...p });
}
const enter = () => key("Enter", { code: "Enter", vk: 13, text: "\r" });
const escape = () => key("Escape", { code: "Escape", vk: 27 });
const ctrl = (k, commands) => key(k, { with: ["ctrl"], code: `Key${k.toUpperCase()}`, commands });
async function type(s) {
  for (const c of s) await b.send("Input.dispatchKeyEvent", { type: "keyDown", text: c, key: c }).then(() => b.send("Input.dispatchKeyEvent", { type: "keyUp", key: c }));
}
const rows = () => b.eval(`[...document.querySelectorAll(".xterm-rows > div")].map((d) => d.textContent.replace(/\\u00a0/g, " ").trimEnd())`);
async function until(what, f, ms = 15000) {
  const end = Date.now() + ms;
  let v;
  while (Date.now() < end) {
    v = await f().catch(() => undefined);
    if (v) return v;
    await sleep(100);
  }
  throw new Error(`waited for ${what}: ${JSON.stringify((await rows().catch(() => [])).slice(-6))} ${(await b.text().catch(() => "")).slice(-300)}`);
}
/** A line that's exactly s: the command itself has more around it. */
const sees = (s, ms) => until(s, async () => (await rows()).includes(s), ms);
const run = async (cmd) => (await type(cmd), await enter());
const button = (name) => until(`the button ${name}`, () => b.eval(`!!([...document.querySelectorAll("button")].find((x) => x.innerText.trim() === ${JSON.stringify(name)} && !x.disabled))`)).then(() => b.clickText(name, "button"));
const step = async (what, f) => {
  try {
    const r = await f();
    check(what, r !== false, r);
  } catch (e) {
    check(what, false, e.message);
  }
};
const shot = async (name) => opt.shots && (await b.shot(join(opt.shots, `${name}.png`)));
const size = () => b.eval(`document.querySelectorAll(".xterm-rows > div").length`);
/** What stty says after word is what's shown, and what the page told the server. */
async function sizeSaid(word) {
  const said = await until("the size", async () => (await rows()).find((l) => new RegExp(`^${word} \\d+ \\d+$`).test(l)));
  if (said !== `${word} ${asked.rows} ${asked.cols}` || asked.rows !== (await size())) throw new Error(`${said}, asked ${JSON.stringify(asked)}, ${await size()} rows shown`);
}
const open = async () => {
  await button("Open terminal");
  await b.waitText("Connected", 40000);
};

try {
  await b.send("Page.addScriptToEvaluateOnNewDocument", { source: `window.cspReports = []; document.addEventListener("securitypolicyviolation", (e) => cspReports.push(e.effectiveDirective + " " + e.sourceFile));` });
  await b.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: "light" }] });
  await b.goto(base + page);
  await b.waitFor(`[...document.querySelectorAll("button, a")].some((e) => /sign in/i.test(e.innerText))`);
  await thunderLogin(b, "admin", readFileSync(passwordFile, "utf8").trim());
  await b.waitFor(`location.origin === ${JSON.stringify(base)}`);
  await b.goto(base + page);
  await b.waitFor(`!!document.querySelector("h1")`);

  if (stage === "off") {
    await step("the page says that the environment doesn't allow it", () => b.waitText("doesn't allow terminals"));
    await shot("off");
  } else if (stage === "noshell") {
    await step("an image without a shell says so", async () => {
      await button("Open terminal");
      await b.waitText("This image has no shell", 40000);
    });
    await shot("noshell");
  } else {
    await step("what to know is said before it opens", () => b.waitText("What you type and see isn't."));
    await shot("before");
    const instances = await b.eval(`[...(document.querySelector("#terminal-instance")?.options ?? [])].map((o) => o.value)`);
    check("both instances can be chosen", instances.length === 2, instances);
    if (instances.length) await b.eval(`(() => { const s = document.querySelector("#terminal-instance"); s.value = ${JSON.stringify(instances.at(-1))}; s.dispatchEvent(new Event("change", { bubbles: true })); })()`);
    await step("it opens", open);
    await step("in the instance that was chosen", async () => (await run("hostname"), await sees(instances.at(-1))));
    await step("the shell has the screen's size", async () => (await run("clear; stty size | sed 's/^/size /'"), await sizeSaid("size")));
    await step("a new size reaches it", async () => {
      const before = await size();
      await b.send("Emulation.setDeviceMetricsOverride", { width: 1000, height: 700, deviceScaleFactor: 1, mobile: false });
      await until("fewer rows", async () => (await size()) !== before);
      await sleep(500);
      await run("clear; stty size | sed 's/^/now /'");
      await sizeSaid("now");
      await b.send("Emulation.setDeviceMetricsOverride", { width: 1366, height: 768, deviceScaleFactor: 1, mobile: false });
      await sleep(500);
    });
    await step("Ctrl+C stops the command, not the terminal", async () => (await run("clear; sleep 500"), await sleep(500), await ctrl("c"), await run("echo back-$((1+1))"), await sees("back-2")));
    await step("colours show, 16 and RGB", async () => {
      await run(String.raw`clear; printf '\033[31mred\033[0m \033[38;2;18;200;86mrgb\033[0m\n'`);
      const got = await until("colours", () => b.eval(`(() => { const s = (t) => [...document.querySelectorAll(".xterm-rows span")].find((x) => x.textContent.trim() === t); const r = s("red"), g = s("rgb"); return r && g && [getComputedStyle(r).color, getComputedStyle(g).color, getComputedStyle(document.querySelector(".xterm-rows")).color]; })()`));
      if (new Set(got).size !== 3) throw new Error(got.join());
    });
    await shot("light");
    await step("vi draws the whole screen and writes a file", async () => {
      await run("rm -f /tmp/t033; vi /tmp/t033");
      await until("vi", async () => (await rows()).filter((l) => l === "~").length > 10);
      await type("ihello from vi");
      await escape();
      await sleep(300); // vi waits a moment: Escape may be the start of an arrow key
      await run(":wq");
      await run("clear; cat /tmp/t033 | sed 's/^/file: /'");
      await sees("file: hello from vi");
    });
    await step("a selection is copied by Ctrl+C, and the next Ctrl+C is the program's", async () => {
      await b.send("Browser.grantPermissions", { permissions: ["clipboardReadWrite", "clipboardSanitizedWrite"], origin: base });
      await run("clear; echo copy-$((40+2))");
      await sees("copy-42");
      const at = await b.eval(`(() => { const r = [...document.querySelectorAll(".xterm-rows > div")].find((d) => d.textContent.replace(/\\u00a0/g, " ").trimEnd() === "copy-42").getBoundingClientRect(); return { x: r.left + 2, y: r.top + r.height / 2 }; })()`);
      const mouse = (type, x, buttons = 1) => b.send("Input.dispatchMouseEvent", { type, x, y: at.y, button: "left", buttons, clickCount: 1 });
      await mouse("mousePressed", at.x);
      for (let i = 1; i <= 5; i++) await mouse("mouseMoved", at.x + i * 40);
      await mouse("mouseReleased", at.x + 200, 0);
      const n = inputs.length;
      await ctrl("c", ["copy"]);
      await sleep(300);
      const got = await b.eval("navigator.clipboard.readText()");
      if (got.trim() !== "copy-42") throw new Error(`copied ${JSON.stringify(got)}`);
      if (inputs.length !== n) throw new Error("it went to the shell too");
      await run("clear; sleep 500");
      await sleep(400);
      await ctrl("c");
      await run("echo again-$((1+2))");
      await sees("again-3");
    });
    await step("Ctrl+V pastes", async () => {
      await run("clear");
      await b.eval(`navigator.clipboard.writeText("echo pasted-$((50+5))")`);
      await ctrl("v", ["paste"]);
      await sleep(300);
      await enter();
      await sees("pasted-55");
    });
    await step("what a program asks is answered, and doesn't count as typing", async () => {
      await run("clear");
      await sleep(300);
      const n = inputs.length;
      await run(String.raw`sleep 2; stty -icanon -echo; printf '\033[6n'; x=$(dd bs=32 count=1 2>/dev/null); stty sane; echo; echo "answer $(echo "$x" | tr -d '\033')"`);
      await until("the answer", async () => (await rows()).some((l) => /^answer \[\d+;\d+R$/.test(l)));
      const marked = inputs.slice(n).filter((i) => i.answer).map((i) => Buffer.from(i.data, "base64").toString());
      const typed = inputs.slice(n).filter((i) => !i.answer).map((i) => Buffer.from(i.data, "base64").toString()).join("");
      if (!marked.some((m) => /^\x1b\[\d+;\d+R/.test(m)) || !typed.includes("sleep 2;")) throw new Error(JSON.stringify({ marked, typed }));
    });
    await step("a lot of output comes whole, and the terminal still answers", async () => {
      const t = Date.now();
      await run("clear; seq 1 200000 | sed 's/^/n/'; echo end-$((7*7))");
      await sees("end-49", 60000);
      if (!(await rows()).includes("n200000")) throw new Error("its last line is missing");
      console.error(`200,000 lines in ${Date.now() - t} ms`);
    });
    await step("Ctrl+Shift+Enter leaves with the keyboard", async () => {
      await key("Enter", { with: ["ctrl", "shift"], code: "Enter", vk: 13 });
      return (await b.eval("document.activeElement.innerText")) === "Close terminal";
    });
    await step("dark", async () => {
      await b.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: "dark" }] });
      await sleep(500);
      const [box, text] = await b.eval(`[getComputedStyle(document.querySelector(".xterm-scrollable-element")).backgroundColor, getComputedStyle(document.querySelector(".xterm-rows")).color]`);
      if (box !== "rgb(29, 36, 44)" || text !== "rgb(230, 235, 240)") throw new Error(`${box} ${text}`);
    });
    await shot("dark");
    await b.send("Emulation.setDeviceMetricsOverride", { width: 390, height: 780, deviceScaleFactor: 1, mobile: true });
    await sleep(600);
    await step("a phone's width doesn't scroll sideways", async () => (await b.eval("document.documentElement.scrollWidth")) <= 390);
    await shot("phone");
    await b.send("Emulation.setDeviceMetricsOverride", { width: 1366, height: 768, deviceScaleFactor: 1, mobile: false });
    await step("exit ends it, and says so", async () => {
      await b.eval(`document.querySelector(".xterm-helper-textarea").focus()`);
      await run("exit");
      await b.waitText("The shell ended.");
    });
    await step("open again, then close", async () => {
      await button("Open again");
      await b.waitText("Connected", 40000);
      await button("Close terminal");
      await b.waitText("The terminal was closed.");
    });
    await step("leaving the page ends it", async () => {
      await button("Open again");
      await b.waitText("Connected", 40000);
      await run("sleep 8765 &");
      await sleep(500);
      await b.clickText("Overview", "nav a");
      await b.waitFor(`!document.querySelector(".xterm")`);
      if ((await b.eval("document.adoptedStyleSheets.length")) !== 0) throw new Error("its style sheets stayed");
    });
    const csp = await b.eval("cspReports");
    check("no CSP report", csp.length === 0, csp);
    if (host) check("over HTTP/2", protocols.has("h2"), [...protocols]);
  }
} catch (e) {
  check("it ran to the end", false, `${e.message} at ${await b.url()}`);
  await shot("failed");
} finally {
  await b.close();
}
process.exit(failed ? 1 : 0);
