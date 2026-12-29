// Signs in to ThunderID's console through tunnel.py, opens its users, and lists every host the browser asked for.
import { homedir } from "node:os"; import { join } from "node:path"; import { pathToFileURL } from "node:url";
const { launch, thunderLogin, sleep } = await import(pathToFileURL(join(homedir(), ".serendip-t018/cdp.mjs")).href);
const [port, out] = process.argv.slice(2); const b = await launch({ port: 9777 }); const hosts = {}, errs = [];
b.on((m) => { if (m.method === "Network.requestWillBeSent") { const h = new URL(m.params.request.url).host; hosts[h] = (hosts[h] || 0) + 1; }
  if (m.method === "Runtime.exceptionThrown") errs.push(m.params.exceptionDetails.text); if (m.method === "Runtime.consoleAPICalled" && m.params.type === "error") errs.push(m.params.args.map((a) => a.value ?? a.description).join(" ").slice(0, 200)); });
try { await b.goto(`http://localhost:${port}/console/`); await thunderLogin(b, "admin", "Trial#Admin040"); await sleep(6000); await b.goto(`http://localhost:${port}/console/users`); await sleep(5000); } catch (e) { console.log("stopped:", e.message); }
console.log("at", (await b.url()).split("?")[0]); console.log((await b.text()).replace(/\s+/g, " ").slice(0, 500)); console.log(hosts, [...new Set(errs)].slice(0, 6)); await b.shot(out); await b.close();
