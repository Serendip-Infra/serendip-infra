# People and groups

How to let people into Serendip, give them access and take it away again. The
console has all of it under **People**, **Groups** and, behind your own name,
**Your account**. Each step has its command too; the full list is in
`../cli-and-mcp.md`, and how it works is in `../architecture/identity.md`.

People, groups and passwords are kept by your identity provider, ThunderID unless
you chose another. **With another one,** people are added and removed there, and
the pages say where. Blocking and signing out still work from here.

## Who may do this

| Role, given at `/` | May |
|---|---|
| Owner | everything here |
| User Administrator | add, block, sign out and remove people, and make password links |
| Groups Administrator | make and delete groups, and change who is in them |

- **Only an Owner** can do these things to someone who manages access, people or
  groups.
- **Nobody gives more than they may give:** adding someone to a group takes the
  right to give that group's roles.
- **User Administrator is a powerful role.** They can make a new password link for
  most people, open it themselves and sign in as that person (RP-378).
- **AI assistants and agents** can read people and groups, and change nothing.
- **After an update from before this feature,** look at your custom roles: one that allows `*` or
  `*/read` now covers people and groups too. If it shouldn't, add `serendip/people/*` and
  `serendip/groups/*` to what it leaves out (RP-386).

## Add someone

**People › Add person.** Give a username and an email: they can sign in with
either. If you like, give a role and a group. With neither, they can sign in but see nothing.

```
serendip access roles list
serendip people add --username ann --email ann@example.com --name "Ann Lee" \
  --role <role ID>@Project/<project ID>
```

You get a link. They open it and choose their own password, which you never see.

- **It's shown only once, works once, and for 24 hours.** Serendip sends no email:
  copy it to them yourself.
- **Send it privately.** Whoever opens it first can sign in as them (RP-374).
- **Lost or expired?** Make another; the earlier one stops working.
- **Give access first, then the link.** A role, or a group that brings one,
  ends a link that wasn't used yet. The page offers a new one.

## A forgotten password

- **Someone else's:** open the person, **Reset password**, and send them the link.
  Their old password works until they use it. If somebody else may know it, block
  them first.

  ```
  serendip people password-link <person ID>
  ```
- **Your own, still known:** **Your account › Change password**.
- **The last Owner's:** a command on the server itself makes the link
  (`../architecture/identity.md`, "A forgotten administrator password").

## Give several people the same access

1. **Groups › New group.** Its name can't be changed later.
2. **Give a role** on the group's page.
3. **Add people.** It counts from their next request, and so does taking someone out.

```
serendip groups create --name builders --description "Who builds the shop"
serendip access assignments create --assignment \
  '{"spec": {"principal": {"type": "group", "id": "<group ID>"}, "roleDefinitionId": "<role ID>", "scope": {"kind": "Project", "id": "<project ID>"}}}'
serendip groups members add <group ID> <person ID>
```

A deleted group's roles go with it. A new group of the same name starts with none.
The group **Administrators** controls ThunderID itself, so it's read only here.

## Take access away

| You want | Do | Then |
|---|---|---|
| to stop someone now | **Block** | Everything they hold is refused from the next request, and their terminals close. Roles and groups stay, so **Unblock** brings them back |
| to end a lost laptop's sign-in | **Sign out everywhere** | Every browser, CLI and assistant signs in again |
| them gone | **Remove person** | Their roles go too. Activity keeps their name. It can't be undone |

```
serendip people block <person ID>
serendip people sign-out <person ID>
serendip people remove <person ID>
```

- **Someone who sponsors AI agents** can't be removed until each agent has another
  sponsor. The answer names them.
- **The last Owner** can't be blocked, removed or taken out of the group that makes
  them Owner.
- **After restoring a platform backup,** someone removed or blocked since it was
  made may be back. Look before you resume.

## Your own account

**Your account** shows your roles and groups, changes your password and signs you
out everywhere. Changing the password signs you out too.

```
serendip account get
serendip account password --password-stdin
serendip account sign-out
```

Opening a terminal in an app, and changing your password, ask for your current
password again, on the sign-in page.

## Privacy and terms on the sign-in page

An Owner sets two links. They show under the sign-in form and under each person's
name. Serendip writes neither text.

```
serendip signin settings set --privacy-url https://example.com/privacy --terms-url https://example.com/terms
```

## What isn't there yet

Google, GitHub, passkeys and a second factor wait for ThunderID 2.0 (RP-375).
Serendip doesn't send email, and people can't sign up by themselves.
