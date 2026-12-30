# T001: the trials that were left (2026-12-29, ThunderID 1.0.4)

Scripts: `trials/`. All on throwaway containers, since removed.

| Question | Answer |
|---|---|
| Can an assistant's token inherit the sign-in's ID? | ThunderID can (`oauth.token_exchange.token_family: inherit`), but **its chart 1.0.4 has no value for it**. Not used |
| Another way to tell sign-ins apart? | **Yes, for every token.** A stamp on the person goes into the token at sign-in. A refreshed token keeps the old stamp, however often it's refreshed, and so does an assistant's token made from it. A new sign-in carries the new one |
| Does a link survive a restart of ThunderID? | **Yes, once the flow shows a page after making the link**, as ThunderID's own flow does. Without that page, the first try after a restart failed, and a link opened but not finished couldn't be opened again. With it, both work until the link is used |
| Is an earlier link still refused, also once opened? | Yes: the stamp is checked on opening and again on saving |
| Does a chart upgrade need the administrator's password? | **No.** Only the setup job reads it, and that's a `pre-install` hook; the Deployment never does (read in the chart; T003 runs an upgrade) |
| ThunderID's console through a private tunnel, on an HTTPS install? | **Yes.** Signed in and listed users with every request going to `localhost`. The proxy gives its own address wherever ThunderID names its public one, except the issuer. The `CONSOLE` client needs the tunnel's address as a redirect |
| Do groups in a token change on refresh? | Not seen here, as the test app had none. ThunderID's source takes them from the sign-in. It no longer matters: decision 5 reads them from the directory |
