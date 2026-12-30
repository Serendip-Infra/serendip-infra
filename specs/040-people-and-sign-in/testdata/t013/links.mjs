// Opens a sign-in page and prints the links on it as JSON (T013, TestSignInLinks_Live):
//   node links.mjs <authorize address> [<directory for pictures> <name>]
import { homedir } from "node:os"; import { join } from "node:path"; import { pathToFileURL } from "node:url";
const { launch, sleep } = await import(pathToFileURL(process.env.CDP ?? join(homedir(), ".serendip-t018/cdp.mjs")).href);
const [address, shots, name] = process.argv.slice(2);
const b = await launch({ port: 9778, width: 1366, height: 768 });
try {
  await b.goto(address);
  await b.waitFor(`!!document.querySelector("input[type=password]")`, 30000);
  await sleep(700);
  console.log(await b.eval(`JSON.stringify([...document.querySelectorAll("a[href]")].filter((a) => a.checkVisibility() && a.closest('[class*="richText"], p')).map((a) => ({ Text: a.innerText, Href: a.href, Target: a.target, Rel: a.rel })))`));
  if (shots) for (const [w, h, scheme] of [[1366, 768, "light"], [390, 780, "dark"]]) {
    await b.send("Emulation.setDeviceMetricsOverride", { width: w, height: h, deviceScaleFactor: 1, mobile: w < 600 });
    await b.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: scheme }] });
    await sleep(700);
    await b.shot(join(shots, `${name}-${w}-${scheme}.png`));
  }
} finally { await b.close(); }
