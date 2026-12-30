// The sign-in page's two forms in a real browser: what the API can't show. No one signs in, and nothing is changed.
// admin@example.com is the first administrator's email unless they changed it, so one unknown person and one known are tried.
//   node signin-page.mjs ISSUER [HOST-RULES]      e.g. http://identity.localhost:30080 "MAP identity.localhost 127.0.0.1:30180"
import { homedir } from "node:os"; import { join } from "node:path"; import { pathToFileURL } from "node:url";
const cdp = await import(pathToFileURL(join(homedir(), ".serendip-t018/cdp.mjs")).href), { sleep } = cdp;
const [issuer, rules] = process.argv.slice(2);
const url = issuer + "/oauth2/authorize?response_type=code&client_id=serendip&redirect_uri=" + encodeURIComponent("http://127.0.0.1:8250/callback") + "&scope=openid&state=x&code_challenge=" + "A".repeat(43) + "&code_challenge_method=S256";
const said = "No match. Check what you typed (capital letters count), or ask for a new link.";
let bad = 0; const check = (w, ok, d) => { if (!ok) bad++; console.log((ok ? "PASS " : "FAIL ") + w + (ok ? "" : " " + JSON.stringify(d))); };
for (const [size, width, height] of [["desktop", 1280, 800], ["phone", 390, 780]]) {
  const b = await cdp.launch({ port: 9361, width, height, args: rules ? ["--host-resolver-rules=" + rules] : [] });
  const fields = () => b.eval(`[...document.querySelectorAll("input")].map((e) => e.name + (e.value ? "=" : "")).join()`), text = async () => (await b.text()).replace(/\s+/g, " ");
  const form = async (first) => { await b.waitFor(`document.querySelector("input")?.name === ${JSON.stringify(first)}`, 30000); await sleep(700); };
  try {
    await b.goto(url); await form("email"); check(size + ": the email's form comes first", (await fields()) === "email,password", await fields());
    for (const who of ["nobody@example.com", "admin@example.com"]) {
      await b.fill("input[name=email]", who); await b.fill("input[type=password]", "not-a-real-one"); await b.clickText("Sign in"); await sleep(1500);
      check(size + ": " + who + " with a wrong password says the same", (await text()).startsWith(said), await text());
    }
    await b.fill("input[name=email]", "someone@example.com"); await b.fill("input[type=password]", "typed");
    await b.clickText("Use username instead"); await form("username"); check(size + ": the username's form asks for both, empty", (await fields()) === "username,password", await fields());
    await b.fill("input[type=password]", "typed"); await b.clickText("Use email instead"); await form("email"); check(size + ": and back", (await fields()) === "email,password", await fields());
  } finally { await b.close(); }
  await sleep(700);
}
process.exit(bad ? 1 : 0);
