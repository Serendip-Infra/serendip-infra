// Signs in to a real console with the username, then with the email, in the same field, as the administrator in facts.json; nothing else is done.
// Run from up.py's WORKDIR, or for staging from its folder with WALK_URL and WALK_MAP (lib.mjs).
import * as L from "../t016/lib.mjs";
for (const [port, who] of [[9364, "admin"], [9365, "admin@example.com"]]) {
  const b = await L.browser(port);
  try { L.check("in as " + who, await L.signIn(b, who, L.facts.admin, "/projects")); await L.sleep(1500); L.check(who + ": the projects show", /Projects/.test(await b.text())); } finally { await L.wipe(b); await b.close(); }
}
await L.done(); process.exit(L.failed() ? 1 : 0);
