import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { forgetShared } from "../api/shared";
import { App } from "../App";
import { leave } from "../lib/passwordAgain";

const answer = (status: number, body: unknown) => new Response(status === 204 ? null : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const problem = (status: number, detail: string, type?: string) => () => answer(status, { title: "no", status, detail, ...(type ? { type } : {}) });

let calls: Array<{ key: string; body: unknown }>;
type Routes = Record<string, unknown>;

/** Answers by method and path, whatever the query; a function answers by itself. */
function mock(routes: Routes) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      const key = `${init.method ?? "GET"} ${url.split("?")[0]}`;
      calls.push({ key, body: init.body ? JSON.parse(init.body as string) : undefined });
      const found = `${init.method ?? "GET"} ${url}` in routes ? routes[`${init.method ?? "GET"} ${url}`] : routes[key];
      if (typeof found === "function") return (found as (url: string) => Response)(url);
      if (found !== undefined) return answer(200, found);
      return url.startsWith("/v1/costs") ? answer(404, { title: "not found", status: 404 }) : answer(200, []);
    }),
  );
}
const sent = (key: string) => calls.filter((c) => c.key === key);

const meta = (id: string, name: string, more = {}) => ({ id, name, resourceVersion: 1, createdAt: "2026-12-01T00:00:00Z", updatedAt: "2026-12-01T00:00:00Z", ...more });
const role = (id: string, roleName: string, more = {}) => ({ metadata: { ...meta(id, roleName), kind: "RoleDefinition" }, spec: { roleName, permissions: [], description: `${roleName} does it.` }, status: {}, builtIn: true, assignableToPeople: true, ...more });
const given = (id: string, type: string, who: string, roleDefinitionId: string, scope: object) => ({ metadata: { ...meta(id, id), kind: "RoleAssignment" }, spec: { principal: { type, id: who }, roleDefinitionId, scope }, status: {} });
const shop = { kind: "Project", id: "p1" };

const sam = { id: "u-sam", username: "sam", name: "Sam Okoro", email: "sam@example.com", blocked: false, lastSeen: "2026-12-01T00:00:00Z" };
const mina = { id: "u-mina", username: "mina", name: "", email: "mina@example.com", blocked: false };
const devs = { id: "g-devs", name: "Developers", description: "Build the shop" };
const club = { id: "g-club", name: "Book club" };
const admins = { id: "g-adm", name: "Administrators", providerManaged: true };
const list = (...items: unknown[]) => ({ items, total: items.length, truncated: false });

const everything = { scope: "/", permissions: [{ actions: ["*"] }] };
const base: Routes = {
  "GET /v1/session": { actor: "person:alex", method: "session", subject: "u-alex" },
  "GET /v1/authorization/permissions": everything,
  "GET /v1/projects": [{ metadata: { ...meta("p1", "shop"), kind: "Project" }, spec: {}, status: {} }],
  "GET /v1/environments": [{ metadata: { ...meta("e1", "development", { ownerRefs: [{ kind: "Project", id: "p1" }] }), kind: "Environment" }, spec: {}, status: {} }],
  "GET /v1/authorization/roleDefinitions": [role("r-reader", "Reader"), role("r-contrib", "Contributor"), role("r-users", "User Administrator", { wholePlatformOnly: true }), role("r-node", "Node Agent", { assignableToPeople: false })],
  "GET /v1/authorization/roleAssignments": [given("a1", "person", "u-sam", "r-reader", { kind: "Environment", id: "e1" }), given("a2", "group", "g-devs", "r-contrib", shop)],
  "GET /v1/people": list(sam, mina),
  "GET /v1/people/u-sam": { ...sam, groups: [devs] },
  "GET /v1/people/u-mina": { ...mina, groups: [] },
  "GET /v1/groups": list(devs, club, admins),
  "GET /v1/groups/g-devs": { ...devs, members: list({ id: "u-sam", username: "sam", blocked: true }) },
};
const link = { url: "https://id.example.com/gate/invite?token=s3cret", expires: "2026-12-30T09:12:00Z" };

const open = (path: string, routes: Routes = {}) => {
  mock({ ...base, ...routes });
  window.history.replaceState(null, "", path);
  render(<App />);
};
const button = (name: string | RegExp) => screen.findByRole("button", { name });
/** Presses it once it can be: it's greyed out until the caller's permissions are known. */
const press = async (name: string | RegExp) => {
  const b = await waitFor(() => {
    const found = screen.getByRole<HTMLButtonElement>("button", { name });
    expect(found.disabled).toBe(false);
    return found;
  });
  fireEvent.click(b);
};
const choose = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const inDialog = async () => within(await screen.findByRole("dialog"));
/** A one-time link or a password is in nothing that lasts. */
const keptNowhere = (secret: string) => {
  expect(window.location.href).not.toContain(secret);
  expect(JSON.stringify({ ...sessionStorage, ...localStorage })).not.toContain(secret);
};

beforeEach(() => vi.stubGlobal("scrollTo", () => {}));
afterEach(() => {
  cleanup();
  forgetShared();
  sessionStorage.clear();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("People", () => {
  it("lists who can sign in, and searches at the server", async () => {
    open("/people", { "GET /v1/people?q=sa&offset=0&limit=50": list(sam) });
    const row = (await screen.findByRole("link", { name: "mina" })).closest("tr")!;
    expect(row.textContent).toContain("Never");
    expect(row.textContent).toContain("Hasn't signed in yet");
    fireEvent.change(screen.getByLabelText("Find a person"), { target: { value: "sa" } });
    await waitFor(() => expect(screen.queryByRole("link", { name: "mina" })).toBeNull());
    expect(screen.getByRole("link", { name: "Sam Okoro" })).toBeTruthy();
  });

  it("reads the next page when asked, keeping what's shown", async () => {
    const many = Array.from({ length: 60 }, (_, i) => ({ ...mina, id: `u${i}`, username: `person${i}` }));
    open("/people", {
      "GET /v1/people": (url: string) => {
        const from = Number(new URL(url, "http://x").searchParams.get("offset"));
        return answer(200, { items: many.slice(from, from + 50), total: 60 });
      },
    });
    await screen.findByText("50 of 60");
    await press("Show more");
    await screen.findByRole("link", { name: "person59" });
    expect(screen.getByRole("link", { name: "person0" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Show more" })).toBeNull();
  });

  it("says where people are managed when that's elsewhere, and still blocks", async () => {
    const elsewhere = problem(501, "people and groups are managed in your identity provider (https://login.example.com), not here", "urn:serendip:problem:people-managed-elsewhere");
    const known = [
      { type: "person", id: "u-sam", displayName: "sam", groups: ["ops"], firstSeen: sam.lastSeen, lastSeen: sam.lastSeen, blocked: true },
      { type: "group", id: "ops", displayName: "Operations", firstSeen: sam.lastSeen, lastSeen: sam.lastSeen },
    ];
    const routes = {
      "GET /v1/people": elsewhere,
      "GET /v1/people/u-sam": elsewhere,
      "GET /v1/groups": elsewhere,
      "GET /v1/authorization/principals": known,
      "GET /v1/authorization/principals?type=person": known.slice(0, 1),
      "GET /v1/account": { id: "u-alex", username: "alex", blocked: false, groups: [], managed: false, managedAt: "https://login.example.com", roles: [] },
    };
    open("/people", routes);
    expect((await screen.findByRole("link", { name: "login.example.com" })).getAttribute("href")).toBe("https://login.example.com");
    expect(screen.queryByRole("link", { name: "Add person" })).toBeNull();
    expect((await screen.findByRole("link", { name: "sam" })).closest("tr")!.textContent).toContain("Blocked");
    cleanup();
    forgetShared();

    open("/people/u-sam", routes);
    await button("Unblock");
    expect(screen.queryByRole("button", { name: /password/ })).toBeNull();
    expect(screen.getByText("Operations")).toBeTruthy();
    await press("More");
    expect(screen.queryByRole("menuitem", { name: /Remove person/ })).toBeNull();
    expect(screen.getByRole("menuitem", { name: /Sign out everywhere/ })).toBeTruthy();
    cleanup();
    forgetShared();

    open("/groups", routes);
    await screen.findByText("Groups are managed at your identity provider");
    cleanup();
    forgetShared();

    open("/account", routes);
    await screen.findByText(/Yours is kept at/);
    expect(screen.queryByRole("button", { name: "Change password" })).toBeNull();
  });
});

describe("Adding a person", () => {
  const fill = async () => {
    fireEvent.change(await screen.findByLabelText("Username"), { target: { value: "robin" } });
    fireEvent.change(screen.getByLabelText("Email"), { target: { value: "robin@example.com" } });
  };

  it("checks what's typed, then shows the link once", async () => {
    open("/people/new", { "POST /v1/people": { person: { id: "u-robin", username: "robin", blocked: false }, passwordLink: link } });
    await press("Add and make the link");
    expect(screen.getByText("Give them a username.")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Username"), { target: { value: "Robin" } });
    expect(screen.getByText(/Use 3 to 32 small letters/)).toBeTruthy();
    expect(sent("POST /v1/people")).toHaveLength(0);
    await fill();
    expect(screen.getByText("With no role or group they can sign in, but see nothing.")).toBeTruthy();
    await screen.findByRole("option", { name: "Contributor" });
    expect(screen.queryByRole("option", { name: "Node Agent" })).toBeNull();
    choose("Role", "r-contrib");
    await screen.findByRole("option", { name: "shop" });
    await press("Add and make the link");
    expect(screen.getByText("Choose where.", { selector: ".field-error" })).toBeTruthy();
    expect(screen.queryByLabelText("Environment")).toBeNull();
    choose("Where", "Project/p1");
    choose("Environment", "Environment/e1");
    expect(screen.getByText("robin gets Contributor in shop, development.")).toBeTruthy();
    choose("Environment", "Project/p1");
    choose("Group", "g-devs");
    expect(screen.queryByRole("option", { name: "Administrators" })).toBeNull();
    expect(screen.getByText("robin gets Contributor in shop, and what Developers has.")).toBeTruthy();
    await press("Add and make the link");
    await screen.findByRole("heading", { name: "robin is added" });
    expect(sent("POST /v1/people")[0]!.body).toEqual({ username: "robin", name: "", email: "robin@example.com", groups: ["g-devs"], roles: [{ roleDefinitionId: "r-contrib", scope: shop }] });
    expect(screen.getByText(link.url)).toBeTruthy();
    keptNowhere("s3cret");
    await press("Add another");
    expect(screen.queryByText(link.url)).toBeNull();
    expect((screen.getByLabelText("Username") as HTMLInputElement).value).toBe("");
  });

  it("suggests a username from the name, until one is typed", async () => {
    open("/people/new", { "GET /v1/people": list({ ...mina, username: "malith" }) });
    const name = await screen.findByLabelText("Name (optional)");
    const user = screen.getByLabelText("Username") as HTMLInputElement;
    fireEvent.change(name, { target: { value: "Malith de Silva" } });
    await waitFor(() => expect(user.value).toBe("malithds"));
    fireEvent.change(user, { target: { value: "mds" } });
    fireEvent.change(name, { target: { value: "Someone Else" } });
    expect(user.value).toBe("mds");
  });

  it("gives a role of the whole platform nowhere else", async () => {
    open("/people/new");
    await screen.findByRole("option", { name: "User Administrator" });
    choose("Role", "r-users");
    const where = screen.getByLabelText("Where") as HTMLSelectElement;
    expect([where.value, where.disabled]).toEqual(["/", true]);
    choose("Role", "r-reader");
    expect([where.value, where.disabled]).toEqual(["", false]);
  });

  it("gives again what failed, with a new link when that ended the first", async () => {
    const second = { ...link, url: "https://id.example.com/gate/invite?token=second" };
    open("/people/new", {
      "POST /v1/people": { person: { id: "u-robin", username: "robin", blocked: false }, passwordLink: link, problems: [{ step: "role", id: "r-contrib", detail: "the store is busy" }] },
      "POST /v1/authorization/roleAssignments": { passwordLinksCancelled: 1 },
      "POST /v1/people/u-robin/passwordLink": second,
    });
    await fill();
    await screen.findByRole("option", { name: "Contributor" });
    choose("Role", "r-contrib");
    choose("Where", "Project/p1");
    await press("Add and make the link");
    await screen.findByText(/the store is busy/);
    await press("Give it again");
    await screen.findByText(second.url);
    expect(screen.queryByText(link.url)).toBeNull();
    expect(screen.queryByText(/They didn't get/)).toBeNull();
    expect(sent("POST /v1/authorization/roleAssignments")[0]!.body).toMatchObject({ spec: { principal: { type: "person", id: "u-robin" }, roleDefinitionId: "r-contrib", scope: shop } });
  });

  it("never shows a link that stopped working, when the new one fails too", async () => {
    open("/people/new", {
      "POST /v1/people": { person: { id: "u-robin", username: "robin", blocked: false }, passwordLink: link, problems: [{ step: "role", id: "r-contrib", detail: "the store is busy" }] },
      "POST /v1/authorization/roleAssignments": { passwordLinksCancelled: 1 },
      "POST /v1/people/u-robin/passwordLink": problem(503, "the identity provider is away"),
    });
    await fill();
    await screen.findByRole("option", { name: "Contributor" });
    choose("Role", "r-contrib");
    choose("Where", "Project/p1");
    await press("Add and make the link");
    await press("Give it again");
    await screen.findByText("the identity provider is away");
    expect(screen.queryByText(link.url)).toBeNull();
    expect(screen.queryByText(/They didn't get the role/)).toBeNull();
    await button("Make the link");
  });
});

describe("A person", () => {
  it("shows their roles, their own and their groups'", async () => {
    open("/people/u-sam");
    const roles = within(await screen.findByRole("region", { name: "Roles" }));
    const rows = await waitFor(() => {
      const found = roles.getAllByRole("row").slice(1).map((r) => r.textContent);
      expect(found[0]).toContain("development");
      return found;
    });
    expect(rows[0]).toBe("Readershop, developmentGiven directlyRemove");
    expect(rows[1]).toBe("ContributorshopThrough Developers");
  });

  it("makes a link to choose a new password", async () => {
    open("/people/u-sam", { "POST /v1/people/u-sam/passwordLink": link });
    await press("Reset password");
    await screen.findByText(/Their password works until they use it/);
    await press("Make the link");
    await screen.findByText(link.url);
    keptNowhere("s3cret");
    await press("Done");
    expect(screen.queryByText(link.url)).toBeNull();
  });

  it("blocks, and shows why it couldn't", async () => {
    open("/people/u-sam", { "POST /v1/people/u-sam/block": problem(409, "nobody else who can sign in would be Owner") });
    await press("Block");
    const d = await inDialog();
    fireEvent.click(d.getByRole("button", { name: "Block" }));
    await d.findByText("nobody else who can sign in would be Owner");
    expect(sent("POST /v1/people/u-sam/block")).toHaveLength(1);
  });

  it("offers nothing on someone only an Owner may change, and says so", async () => {
    open("/people/u-sam", { "GET /v1/people/u-sam": { ...sam, groups: [], needsOwner: true } });
    await screen.findByText("Only an Owner can change someone who manages access.");
    expect(screen.queryByRole("button", { name: "Block" })).toBeNull();
    await press("More");
    for (const i of screen.getAllByRole("menuitem")) expect(i.getAttribute("aria-disabled")).toBe("true");
  });

  it("sends the signed-in person to their own page", async () => {
    open("/people/u-alex", { "GET /v1/people/u-alex": { ...sam, id: "u-alex", username: "alex", groups: [] } });
    const own = await screen.findAllByRole("link", { name: "Your account" });
    expect(own[0]!.getAttribute("href")).toBe("/account");
    expect(screen.queryByRole("button", { name: "Block" })).toBeNull();
  });

  it("removes them once their username is typed, saying what goes", async () => {
    open("/people/u-sam", { "DELETE /v1/people/u-sam": () => answer(204, null) });
    await screen.findByText("Through", { exact: false });
    await press("More");
    fireEvent.click(await screen.findByRole("menuitem", { name: "Remove person" }));
    const d = await inDialog();
    expect(d.getByText("Reader, shop, development")).toBeTruthy();
    expect(d.getByText("Their place in Developers")).toBeTruthy();
    const go = d.getByRole("button", { name: "Remove person" }) as HTMLButtonElement;
    expect(go.disabled).toBe(true);
    fireEvent.change(d.getByLabelText("Type sam to confirm"), { target: { value: "sam" } });
    await waitFor(() => expect(go.disabled).toBe(false));
    fireEvent.click(go);
    await waitFor(() => expect(window.location.pathname).toBe("/people"));
    expect(sent("DELETE /v1/people/u-sam")).toHaveLength(1);
  });

  it("says that roles go too when they couldn't be read", async () => {
    open("/people/u-sam", { "GET /v1/authorization/roleAssignments": problem(500, "the store is busy") });
    await press("More");
    fireEvent.click(await screen.findByRole("menuitem", { name: "Remove person" }));
    expect((await inDialog()).getByText("Every role given to them")).toBeTruthy();
  });

  it("won't remove who answers for an agent", async () => {
    open("/people/u-sam", { "GET /v1/people/u-sam": { ...sam, groups: [], agents: ["gh/release-helper"] } });
    await press("More");
    fireEvent.click(await screen.findByRole("menuitem", { name: "Remove person" }));
    const d = await inDialog();
    expect(d.getByText("gh/release-helper")).toBeTruthy();
    expect(d.queryByRole("button", { name: "Remove person" })).toBeNull();
  });

  it("says when more access ended their link", async () => {
    open("/people/u-mina", { "PUT /v1/groups/g-devs/members/u-mina": { group: "g-devs", person: "u-mina", passwordLinksCancelled: 1 } });
    await press("Add to a group");
    const d = await inDialog();
    await d.findByRole("option", { name: "Developers" });
    fireEvent.change(d.getByLabelText("Group"), { target: { value: "g-devs" } });
    expect(await d.findByText("Contributor, shop")).toBeTruthy();
    fireEvent.click(d.getByRole("button", { name: "Add" }));
    await screen.findByText("Their password link stopped working,");
    await button("Make a new one");
  });

  it("never says someone has no roles when that can't be read", async () => {
    open("/people/u-sam", { "GET /v1/authorization/permissions": { scope: "/", permissions: [{ actions: ["serendip/people/*", "serendip/groups/read"] }] }, "GET /v1/authorization/roleAssignments": [] });
    await screen.findByText("Your roles don't show who has which role.");
    expect(screen.queryByText(/sees nothing/)).toBeNull();
    expect(sent("GET /v1/authorization/roleAssignments")).toHaveLength(0);
    expect(sent("GET /v1/platform/restore")).toHaveLength(0);
  });
});

describe("Without a role on the whole platform", () => {
  it.each(["people", "groups"])("says whose %s are", async (what) => {
    open(`/${what}`, { [`GET /v1/${what}`]: problem(403, `missing serendip/${what}/read at /`) });
    await screen.findByText(`You can't see ${what} here`);
    expect(screen.queryByText(/missing serendip/)).toBeNull();
  });
});

describe("Groups", () => {
  it("lists them with what they bring", async () => {
    open("/groups");
    expect((await screen.findByRole("link", { name: "Developers" })).closest("tr")!.textContent).toContain("Build the shop");
    await screen.findByText("Contributor, shop");
    expect(screen.getByRole("link", { name: "Administrators" }).closest("tr")!.textContent).toContain("read only");
  });

  it("makes one and opens it", async () => {
    open("/groups", { "POST /v1/groups": { id: "g-new", name: "Ops" } });
    await press("New group");
    const d = await inDialog();
    fireEvent.click(d.getByRole("button", { name: "Create group" }));
    expect(d.getByText("Give it a name.")).toBeTruthy();
    fireEvent.change(d.getByLabelText("Name"), { target: { value: " Ops " } });
    fireEvent.click(d.getByRole("button", { name: "Create group" }));
    await waitFor(() => expect(window.location.pathname).toBe("/groups/g-new"));
    expect(sent("POST /v1/groups")[0]!.body).toEqual({ name: "Ops", description: "" });
  });

  it("adds several people, and keeps who couldn't be", async () => {
    const robin = { ...mina, id: "u-robin", username: "robin" };
    open("/groups/g-devs", { "GET /v1/people": list(sam, mina, robin), "PUT /v1/groups/g-devs/members/u-mina": { passwordLinksCancelled: 1 }, "PUT /v1/groups/g-devs/members/u-robin": problem(403, "this brings a role you can't give") });
    await press("Add people");
    const d = await inDialog();
    fireEvent.click(await d.findByLabelText(/mina/));
    expect(d.queryByLabelText(/Sam/)).toBeNull(); // in it already
    fireEvent.click(d.getByLabelText(/robin/));
    fireEvent.click(d.getByRole("button", { name: "Add" }));
    await d.findByText("robin couldn't be added:");
    expect(d.getByText("this brings a role you can't give")).toBeTruthy();
    expect((d.getByLabelText(/robin/) as HTMLInputElement).checked).toBe(true);
    fireEvent.click(d.getByRole("button", { name: "Cancel" }));
    await screen.findByText(/One unused password link/);
  });

  it("changes nobody in a group whose roles one can't give", async () => {
    open("/groups/g-devs", { "GET /v1/groups/g-devs": { ...devs, needsRoles: true, members: list({ id: "u-sam", username: "sam", blocked: false }) } });
    await screen.findByText("You can't give this group's roles, so you can't change its people.");
    expect(screen.queryByRole("button", { name: "Add people" })).toBeNull();
    expect(screen.queryByRole("button", { name: /Take out/ })).toBeNull();
  });

  it("takes someone out, saying what they lose", async () => {
    open("/groups/g-devs", { "DELETE /v1/groups/g-devs/members/u-sam": () => answer(204, null) });
    await press("Take out sam");
    const d = await inDialog();
    await d.findByText("Contributor, shop");
    fireEvent.click(d.getByRole("button", { name: "Take out" }));
    await waitFor(() => expect(sent("DELETE /v1/groups/g-devs/members/u-sam")).toHaveLength(1));
  });
});

describe("Your account", () => {
  const account = { id: "u-alex", username: "alex", name: "Alex Kim", email: "alex@example.com", blocked: false, groups: [devs], managed: true, roles: [{ id: "a1", role: "Owner", scope: {} }, { id: "a2", role: "Contributor", scope: shop, group: { id: "g-devs", name: "Developers" } }] };

  it("shows one's own roles, which need no right to be read", async () => {
    open("/account", { "GET /v1/account": account });
    const mine = within(await screen.findByRole("region", { name: "What you can do" }));
    await mine.findByText("shop");
    expect(mine.getAllByRole("row").slice(1).map((r) => r.textContent)).toEqual(["OwnerThe whole platformGiven directly", "ContributorshopThrough Developers"]);
  });

  it("asks for the old password first, then takes the new one", async () => {
    const went = vi.spyOn(leave, "to").mockImplementation(() => {});
    open("/account", { "GET /v1/account": account, "POST /v1/account/password": { signedOut: true } });
    await press("Change password");
    expect(went).toHaveBeenCalledWith("/auth/confirm?return=%2Faccount");
    cleanup(); // the trip, and back
    render(<App />);
    const d = await inDialog();
    fireEvent.change(d.getByLabelText("New password"), { target: { value: "too short" } });
    expect((d.getByLabelText("New password") as HTMLInputElement).type).toBe("password");
    fireEvent.click(d.getByRole("button", { name: "Show new password" }));
    expect((d.getByLabelText("New password") as HTMLInputElement).type).toBe("text");
    fireEvent.click(d.getByRole("button", { name: "Hide new password" }));
    fireEvent.click(d.getByRole("button", { name: "Change password" }));
    expect(d.getByText("Use at least 12 characters.")).toBeTruthy();
    fireEvent.change(d.getByLabelText("New password"), { target: { value: "correct horse battery" } });
    fireEvent.change(d.getByLabelText("The same again"), { target: { value: "correct horse" } });
    expect(d.getByText("They aren't the same.")).toBeTruthy();
    expect(sent("POST /v1/account/password")).toHaveLength(0);
    fireEvent.change(d.getByLabelText("The same again"), { target: { value: "correct horse battery" } });
    expect(d.getByText(/\(hidden\)/)).toBeTruthy();
    expect(d.queryByText(/correct horse/)).toBeNull();
    fireEvent.click(d.getByRole("button", { name: "Change password" }));
    await screen.findByText("Your password is changed");
    expect(sent("POST /v1/account/password")[0]!.body).toEqual({ password: "correct horse battery" });
    keptNowhere("correct horse");
  });

  it("asks again when that was too long ago", async () => {
    sessionStorage.setItem("serendip.password-again", JSON.stringify({ pressed: "new-password", at: Date.now() }));
    const went = vi.spyOn(leave, "to").mockImplementation(() => {});
    open("/account", { "GET /v1/account": account, "POST /v1/account/password": problem(403, "enter it", "urn:serendip:problem:confirm-sign-in") });
    const d = await inDialog();
    for (const l of ["New password", "The same again"]) fireEvent.change(d.getByLabelText(l), { target: { value: "correct horse battery" } });
    fireEvent.click(d.getByRole("button", { name: "Change password" }));
    fireEvent.click(await d.findByRole("button", { name: "Enter it again" }));
    expect(went).toHaveBeenCalledOnce();
    keptNowhere("correct horse");
  });
});

describe("The menu under the person's name", () => {
  const menu = async (session: object) => {
    open("/account", { "GET /v1/session": { ...(base["GET /v1/session"] as object), ...session } });
    fireEvent.click(await button(/alex$/));
  };
  it("has the privacy and terms pages when they're set", async () => {
    await menu({ privacyUrl: "https://example.com/privacy", termsUrl: "https://example.com/terms" });
    expect(screen.getByRole("link", { name: "Privacy" }).getAttribute("href")).toBe("https://example.com/privacy");
    expect(screen.getByRole("link", { name: "Terms" }).getAttribute("rel")).toBe("noopener noreferrer");
  });
  it("has neither when they aren't, and never another kind of address", async () => {
    await menu({ privacyUrl: "javascript:alert(1)" });
    expect(screen.getAllByRole("link", { name: "Your account" }).length).toBeGreaterThan(0);
    expect(screen.queryByRole("link", { name: "Privacy" })).toBeNull();
    expect(screen.queryByRole("link", { name: "Terms" })).toBeNull();
  });
});
