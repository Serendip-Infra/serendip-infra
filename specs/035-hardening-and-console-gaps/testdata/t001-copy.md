# T001: the passages of 20 words or more, by file

Each is cut, moved or excepted in T018 (criterion 26).

**T018 (2026-12-27): all of them are cut or moved, none excepted.**
`ui/scripts/check-copy.mjs`, part of the console's tests and build, finds no
text of 20 words or more. The list below is what there was.

## `App.tsx`

- [ ] 160: Serendip was restored from a backup taken {…} and is paused: it answers reads and changes nothing until an Owner of the platform reviews the restore and resumes. Review the restore

## `components/Delete.tsx`

- [ ] 152: Delete {…} {…}? It goes, together with everything it owns, listed below. / This removes it from Serendip. The delete is recorded as an approval, decided by your roles, and can't be undone. {…} {…} {…} {…} {…} Deleting… / Delete {…} Cancel

## `lib/componentForm.ts`

- [ ] 162: Use an https:// or SSH URL, without a user name and password, a query or a fragment. Put a credential in a Secret instead.

## `lib/https.ts`

- [ ] 267: Set SERENDIP_ADDR to a loopback address, such as 127.0.0.1:8088, and restart serendipd: the console over TLS doesn't open while the plain one reaches other machines.

## `lib/investigations.ts`

- [ ] 32: No runner took it in time. Start a watcher, use the Claude Code plugin, or connect a model on the AI settings page.

## `lib/nodes.ts`

- [ ] 94: Plain HTTP: its agent hasn't used TLS yet, and the channel keeps plain HTTP open until every machine's agent has
- [ ] 217: The cluster still runs its bundled ingress controller, which Serendip doesn't use. A topology plan that removes it, keeping the gateway definitions, waits for a person to approve it under Topology plans; nothing changes until then.

## `lib/topology.ts`

- [ ] 6: {…} nodes in the cluster. More machines alone don't make it survive losing one: see Nodes for what each layer survives.

## `screens/AISettings.tsx`

- [ ] 42: AI investigations read an incident's records and stored data, then report likely causes with evidence. A runner does the work: the built-in runner with the connection below, a watcher (serendip investigate --watch), or the Claude Code plugin.
- [ ] 174: Sends one short request to the model, asking it to call a tool, and records how it went. It can take up to a minute.
- [ ] 231: A Secret holding the key. The server reads it for you, so you need to be allowed to read its value.

## `screens/Access.tsx`

- [ ] 129: Roles assigned here apply to {…} {…} and everything it owns. Roles assigned higher up apply here too, and a role assigned lower down never takes access away.
- [ ] 254: Remove {…} at this scope? They lose what this role gives here and below, unless another role grants it. You can assign it again later. {…} Removing… / Remove assignment Cancel
- [ ] 434: A deployment with its own identity, as its component in its environment, or its principal ID. Turn the identity on in the deployment's settings first.
- [ ] 473: A workload holds only Secrets roles, here or on a Secret, in its own Project or above it. Its pods then read (or, with Secrets Officer, write) those Secrets' values through the secrets store with their own credentials. It never deletes one.
- [ ] 588: Workloads have no groups: only roles assigned to the workload itself apply, and it uses them only to read or write Secrets' values.
- [ ] 593: Agents have no groups: only roles assigned to the agent itself apply. Its deletes need an approval, and it can never change who has access.

## `screens/Alerts.tsx`

- [ ] 570: Fires while any certificate the platform serves can't be renewed, has under 21 days left and isn't renewing, or has ended.
- [ ] 891: Alerts when a machine stays unhealthy, Serendip's own backup fails, or a certificate can't be renewed. They work without the observability package.

## `screens/Applications.tsx`

- [ ] 59: An application groups the components you deploy together. Create one to start, or start from a template that makes one and its components for you.

## `screens/Approvals.tsx`

- [ ] 101: {…}? The backup is copied first, and only a complete copy replaces the volume's data. Anything written since the backup is lost.
- [ ] 103: {…}? Serendip carries it out at once if nothing changed since the request; if anything did, it fails and nothing is deleted.
- [ ] 176: Every delete, and every machine's join, drain or removal and every topology plan run, is recorded here. Your roles approve what they allow at once; requests that need a person wait below.
- [ ] 468: Reject this request? Nothing is installed on the machine, and its agent's credential is refused from now on. / Reject this request? Nothing {…}, and it can't be approved later. {…} Approve / Reject Cancel

## `screens/BackupVaults.tsx`

- [ ] 39: A backup vault is a place outside the cluster that backups are sent to: a bucket in any S3-compatible store. Backups are encrypted before they leave the node. Create backup vault
- [ ] 140: To read backups another Serendip made here, choose the Secret holding the key you saved then. Otherwise leave it, and Serendip makes a key next.
- [ ] 161: The store's credentials are Secrets. Create those first, through the API or serendip secrets create; their values are never shown here. Once the vault is saved, Serendip checks that it can write, read and delete there.
- [ ] 333: If a cluster was lost, or a Project was deleted by mistake, its backups are still here. Look for them, then add them to a Project to restore from them. Nothing in the vault changes.
- [ ] 475: {…} confirmed on {…} that the key is saved outside this cluster. / Confirmed as saved. Without it, no backup here can be read. It can't change.
- [ ] 487: Backups are encrypted with this key. If the cluster is lost, only a copy you saved elsewhere can read them, so no backup starts until you confirm you have one.
- [ ] 513: Make a new key in place of the one nobody confirmed? / Make the key? It's shown once. Have your password manager, or paper, ready.
- [ ] 520: Shown only now. Save it outside this cluster, hyphens included, before you leave this page. {…} The browser didn't allow copying. Select the text and copy it. Copied / Copy key

## `screens/Components.tsx`

- [ ] 164: Set from Secrets' values in every Environment, unless an Environment overrides one. Values are never shown. Each Environment's delivery is on the Deploy tab.
- [ ] 174: Mounted in {…} in every Environment, unless an Environment overrides one. Each Environment's deployment reads them with its own identity; delivery is on the Deploy tab. Values are never shown.
- [ ] 455: Each sets a variable from one key of a Secret's value, in every Environment. The value goes to the workload only; it isn't stored with the component or shown.
- [ ] 466: Each mounts one key of a Secret's value as a file, in every Environment. Each Environment's deployment reads it with its own identity, which needs Secrets User on the Secret. The value never passes through Serendip or the cluster's store.
- [ ] 533: Building from source needs the {…} package, which is still installing / isn't ready / isn't installed. Serendip refuses a new or changed source until it's ready. See packages
- [ ] 569: For a private repository: a Secret holding the user name and password or token. It's read only for the build and never shown back. Naming one needs permission to read its value.
- [ ] 579: Auto-build can't see new commits on an SSH URL: use the https:// URL, or trigger builds yourself. / Serendip checks the branch for new commits every 5 minutes; no webhook is needed. If it can't reach the repository, the component says so.

## `screens/Costs.tsx`

- [ ] 187: The Projects and these lines add up to the total exactly. Shared costs stay here and are never spread to Projects.
- [ ] 513: An allocation policy, not what CPU or memory cost to buy: each node's cost is split between CPU and memory by this weight. 1 to 99.

## `screens/Deploy.tsx`

- [ ] 94: This application isn't in a Project, so it has no Environments to deploy to. Applications created in a Project deploy through its pipeline.
- [ ] 187: A backup is restored into it once you deploy here. / Its files are kept, unattached. Deploying here attaches them again.
- [ ] 617: Give this deployment its own identity A workload principal that role assignments can name, and short-lived credentials its pods use with the secrets store, renewed by the platform. Each environment's deployment has its own (Azure: a system-assigned managed identity). It can hold Secrets User or Secrets Officer only.
- [ ] 652: Its principal ID is made when you save, and shown here. Then give it a role on the Secrets it needs.
- [ ] 654: Turning it off removes the identity, every role assignment it holds, and what it made in the cluster and the secrets store. Its pods roll once. Turning it on again makes a new principal ID.
- [ ] 694: The component sets {…} in every environment. Add one of those names to replace its Secret or key in {…} only, or a new name to add one.
- [ ] 709: The component mounts {…} in every environment. Add one of those names to replace its Secret or key in {…} only, or a new name to add one.{…}
- [ ] 724: The platform's settings couldn't be read ({…}), so only environment variables can be changed now. Other settings are kept as they are.

## `screens/HTTPSForm.tsx`

- [ ] 36: Sign-in will be at identity.{…}. Changing the domain later, under Settings › Domain and certificates, restarts every app and the gateway's proxy once, and everyone signs in again.
- [ ] 40: Changing only the certificates restarts no app, and sign-in stays at identity.{…}: the gateway and the console serve the new certificates once they're issued.
- [ ] 42: Turning HTTPS on, or changing the domain, restarts every app and the gateway's proxy once, and moves sign-in to identity.{…}: everyone signs in again, and tokens from before stop working.
- [ ] 88: The domain An address name for this machine (recommended) Not offered: no IPv4 address of {…} is known. / A name under sslip.io that resolves to one of the machine's addresses, so nothing needs registering. With Serendip's internal CA only. It depends on sslip.io's public DNS and on the address staying the same. Your own domain (recommended if you have one) A name you control, such as lab.example.com. You make two DNS records for it, pointing at this machine. Decide later: plain HTTP on this machine / Off: plain HTTP on this machine As before: the console on this machine's port, sign-in and apps on the gateway's port 30080. HTTPS can be set at any time under Settings › Domain and certificates. / The console on this machine's port, sign-in and apps on the gateway's port 30080. The certificates and the listeners for the domain are removed. {…} {…} {…} {…} {…} {…}
- [ ] 386: Make these records at your DNS provider (any one of the addresses will do; for a machine reached over Tailscale, its Tailscale address): {…} Name Type Value {…}
- [ ] 517: Browsers, phones and the CLI trust the platform's addresses once they trust this CA. Before you trust it, compare its SHA-256 fingerprint with the one your system shows for the file: it's the same on every page that offers it, and in serendip https ca on the node. {…} Download as PEM (.crt, for Linux) Copied / Copy fingerprint The .cer file is the certificate itself (DER), so its file hash is the fingerprint above. {…} The browser didn't allow copying. Select the text and copy it.
- [ ] 559: Windows (Edge, Chrome) Download the CA (.cer). Compare: in PowerShell, certutil -hashfile $HOME\Downloads\{…} SHA256 prints the fingerprint (older Windows puts spaces in it). Double-click the file, then Install Certificate… › Current User › Place all certificates in the following store › Browse › Trusted Root Certification Authorities › Next › Finish, and Yes to the warning. Restart the browser. Windows' own curl also needs --ssl-no-revoke with these certificates, because this CA publishes no revocation list. The serendip CLI doesn't use Windows' store: it trusts the CA by its fingerprint at sign-in. macOS (Safari, Chrome) Download the CA (.cer). Compare: shasum -a 256 ~/Downloads/{…} Double-click the file: Keychain Access adds it to the login keychain. Double-click the certificate there, open Trust, set “When using this certificate” to Always Trust, and close it with your password. Linux (the system and Chrome) Download it as PEM (.crt). Compare: openssl x509 -in {…} -noout -fingerprint -sha256 (the same digits, in capitals with colons). Debian and Ubuntu: sudo cp {…} /usr/local/share/ca-certificates/ && sudo update-ca-certificates. Fedora and RHEL: sudo trust anchor {…}. Chrome and Chromium: Settings › Privacy and security › Security › Manage certificates, then import it as a trusted authority for websites. Firefox (every system) Firefox keeps its own list. Settings › Privacy & Security › Certificates › View Certificates… › Authorities › Import…, choose the file (.cer or .crt). Tick “Trust this CA to identify websites”, compare the SHA-256 fingerprint it shows under View, then OK. Android Download the CA (.cer) on the phone. Settings › Security › More security settings › Encryption & credentials › Install a certificate › CA certificate, then Install anyway and choose the file. The path differs a little between makers. Compare the fingerprint under Trusted credentials › User, where the certificate's details show its SHA-256. Chrome trusts it after this. Other apps trust certificates added by the user only if they choose to. iPhone and iPad Open this page in Safari on the device and download the CA (.cer), then Allow. Settings › General › VPN & Device Management › the downloaded profile › Install. Its More Details shows the SHA-256 fingerprint to compare. Settings › General › About › Certificate Trust Settings: turn on full trust for it.

## `screens/HTTPSSettings.tsx`

- [ ] 222: {…}. The console, sign-in and every app are reached through that machine alone, whatever the other machines run. / sslip.io's public DNS answers this name: if it's unreachable, or the machine's address changes, the names stop working. A domain of your own avoids both.
- [ ] 304: Turning HTTPS off removes the certificates and the listeners for {…}, and moves sign-in back to the gateway's port 30080: everyone signs in again.
- [ ] 309: Check looks the names up from this machine, asks the CA's directory and tries the DNS provider's credentials. It changes nothing. Checking… / Check {…} {…}
- [ ] 511: It replaces the uploaded one, if any. It's checked first: it must load with its key, be for servers and not a CA's, and be valid for at least 7 more days; while it serves the domain, it must name the domain and *.domain.

## `screens/IncidentChat.tsx`

- [ ] 142: Its answers may then also read Deployments' live state, events and logs from the cluster, from the next read on. It's recorded as allowed by you.
- [ ] 218: No runner is available to answer. Connect a model on the AI settings page, or run serendip investigate --watch on your machine, then ask again.
- [ ] 284: This sends the request above as you, through the ordinary route, so your roles decide it. The audit log records this conversation as its cause.

## `screens/Incidents.tsx`

- [ ] 369: Not in an incident. Its rule's own setting decides whether its Alerts open one; you can open one by hand.
- [ ] 651: Not resolved yet, so it closes only as a false or benign positive: there's nothing to fix. Otherwise resolve it first.
- [ ] 658: A high-severity true positive closes only with a postmortem that has a summary and a root cause. Write it below first.
- [ ] 915: A runner drafts it from the timeline, the causes people accepted and the recommendations applied. Nothing is written to the incident until you save it in the editor.
- [ ] 920: An AI draft from {…} is ready. It opens in the editor for you to check; nothing is saved until you save. Edit with the AI draft

## `screens/Insights.tsx`

- [ ] 281: Each Application is measured on its own, in {…} (chosen / defaulted to the pipeline's last Environment). There is no Project total: DORA measures one application at a time.

## `screens/Investigations.tsx`

- [ ] 116: Not investigated yet. An investigation reads this incident's records and its stored logs, metrics and traces, then reports the likely causes with the evidence for each. It changes nothing.
- [ ] 255: What the server dropped from the report The report was checked against what the run actually read. The server changed or left out these parts. {…}
- [ ] 286: It found no likely cause from stored data, and it was refused reads of the live cluster. A new run can continue from what it found, with cluster access. / It's asking for reads of the live cluster. Allowing them lets this run read Deployments' live state, events and logs from its next read on. {…} {…}
- [ ] 471: {…} ({…}) {…} Addresses: {…} On {…} Advice only: nothing to apply. {…} {…} {…} {…} Applying it needs write access where it applies; your roles don't include that. {…} {…}

## `screens/Networking.tsx`

- [ ] 169: Connections to and from the component, one row per minute for each pair of ends, counting connections, not requests; a refused row counts the network layer's refusals, so one attempt's retries can count more than once. Refused connections are listed first. An end isn't named (Not shown) when it's in another Environment, your roles don't let you read it, or the Environment has more than 20 Deployments you can read.
- [ ] 316: Traces can hold sensitive data, so reading them needs its own permission (Log Reader, Contributor or Owner), which your roles here don't include.
- [ ] 330: Traces with a span from this component, newest first. A component sends traces once it's redeployed after the tracing package is installed: it's given a standard OpenTelemetry endpoint (OTEL_EXPORTER_OTLP_ENDPOINT).
- [ ] 414: Trace {…} {…} span / spans over {…}. Each bar is a span, placed by when it started; nested spans are indented under the span that started them. Some spans are from components your roles don't let you read, and aren't shown. The trace has more spans than one read returns: some aren't shown. {…} {…}

## `screens/Nodes.tsx`

- [ ] 361: An invitation lets one machine ask to join. Its code works once, until it expires; the join still waits for your approval.
- [ ] 481: Shown only now: Serendip keeps only a hash of the code. Copy it before you close this. {…} It expires {…}. The browser didn't allow copying. Select the text and copy it. Copied / Copy command / Copy code Done
- [ ] 524: Serendip proposes a plan when the machines could do better together, such as three control-plane members for high availability. Nothing changes until a person approves it.
- [ ] 618: Run these {…} steps? They run one at a time; each is checked before the next, and a failed check stops the plan where it is, with the cluster's state said below.
- [ ] 687: These apps' files are on this machine only, and removing it loses them: / These apps' files are on this machine only, so they can't move off it: {…}
- [ ] 806: Move every pod off {…} and keep it cordoned? It's recorded as an approval, with the pods it moves; your roles may approve it at once.
- [ ] 820: Take {…} out of the cluster and uninstall the cluster from it? Copies of replicated volumes are made on other machines first, then its pods move. It's refused while it would lose the control plane's quorum, or data on a volume only this machine holds that you haven't named.

## `screens/Notifications.tsx`

- [ ] 32: Notifications carry alert content (summaries, component, environment and project names, values) to the service you choose: Telegram, your email relay or a webhook's receiver. It leaves this machine, so choose services you trust with that.
- [ ] 206: To find the chat ID: send your bot a message in the chat you want (for a group, add the bot and send a message there), then press Find chat. It asks Telegram once for the chats the bot has seen; nothing is saved. Asking Telegram… / Find chat {…} {…} {…}
- [ ] 357: For an in-house receiver on the LAN, for example. Loopback, the cloud metadata address and the cluster's own addresses are never allowed.
- [ ] 474: Telegram, email through an SMTP relay, or a signed webhook (n8n, Node-RED, Apprise and others take it from there). Creating one needs the right to write channels where it belongs; the server decides.
- [ ] 544: Free choices: a Gmail account with 2-Step Verification and an app password (smtp.gmail.com, 587 with STARTTLS or 465 with TLS; about 500 messages a day). Or a relay such as Brevo (smtp-relay.brevo.com, 587, 300 a day free), which needs a domain you own and have authenticated, or mail lands in spam. Serendip reports “accepted by the relay”, never “delivered”: what happens after the relay is the relay's.
- [ ] 750: Serendip pings an outside monitor while it can alert: the evaluator has run in the last 2 minutes, deliveries are running and the store answers. When the pings stop, the monitor raises the alarm. The monitor must not run on this machine. healthchecks.io's free tier, Uptime Kuma's push monitors or Gatus on a second device all work.

## `screens/Observability.tsx`

- [ ] 356: Logs can hold sensitive data, so reading them needs its own permission (the Log Reader role), which your roles here don't include.
- [ ] 369: Searching… / Lines containing the phrase, or every line when it's empty, newest first. Lines stay searchable after their instance is replaced, until they reach the package's retention period.

## `screens/Platform.tsx`

- [ ] 130: Serendip reads the network layer; it doesn't install or change it. Moving a cluster to another network plugin is a reinstall.
- [ ] 165: Last good backup {…}. / Never backed up: if this machine is lost, its people, roles and Secrets go with it. Serendip's own backup
- [ ] 394: From 1m to 1h. A change reaches a file within the interval plus about 90s, the cluster's own refresh of the volume.
- [ ] 441: Optional parts of the platform. Each is installed only when someone asks for it, and costs memory and CPU while it runs.

## `screens/PlatformBackup.tsx`

- [ ] 113: Everything Serendip needs to come back on a new machine: its store, the Secrets' values, the people who sign in and their roles. Apps' volumes have their own backups, under Volumes.
- [ ] 117: Whoever holds the vault's files and the recovery kit can read every Secret. Keep the kit where only the platform's Owners can reach it.
- [ ] 136: Not set up: nothing backs Serendip up. If this machine is lost, its people, roles and Secrets are lost with it.
- [ ] 174: No more platform backups are made, by schedule or by hand. Those already made stay, in the vault and in the list below.
- [ ] 229: During each backup, sign-in and Secrets stop while their files are copied. Apps that are already running keep serving. {…} Past {…} the backup fails and both start again.
- [ ] 282: Recommended: every day at {…}, keeping {…}. It's filled in below; nothing is scheduled until you save, and nothing runs until the recovery kit is saved.
- [ ] 289: A recovery kit names its vault. After a change of vault, no backup runs until a new kit is made and confirmed.
- [ ] 311: Once a new backup is good, older scheduled ones beyond this number are deleted. Ones made by hand don't count.
- [ ] 361: A short text with all a restore needs: where the vault is, its credentials and its encryption key. On a new machine, serendipd restore --kit reads it, and nothing else. It's shown once, so no platform backup runs until you confirm you saved it.
- [ ] 366: {…} confirmed on {…} that the kit is saved outside this cluster. Since then the vault or one of its keys changed, so that kit can't restore new backups. Backups go on; make a new kit and save it.
- [ ] 372: It was shown to {…} {…}, and nobody has confirmed saving it. Confirm below with the copy you saved, or make it again.
- [ ] 402: Make the kit? It's shown once. Have your password manager, or a file kept off this machine, ready. Making it needs permission to read the vault's three Secrets.
- [ ] 406: Shown only now. Save all of it, exactly as it is, outside this cluster before you leave this page. Anyone with it and the vault can read every Secret. {…} The browser didn't allow copying. Select the text and copy it. Copied / Copy kit
- [ ] 671: Serendip answers reads and changes nothing until an Owner of the platform resumes it here. Nothing below runs before then. {…}
- [ ] 806: Their images may not have come back with the cluster. After the resume each is looked for, and built again at the same commit when it's gone, before its app starts. A rebuilt image isn't byte for byte the old one: its base image may have moved.
- [ ] 862: These Deployments are pinned to a release the backup doesn't hold. Each waits, naming it, until it's pinned to another release or to none: {…}
- [ ] 941: Resume? Everything starts: approved operations run, missed schedules catch up, and the volumes are restored, emptied or left as chosen. It's recorded in the audit log, and can't be undone. If the review changed since you read it, the resume is refused: read it again.

## `screens/Projects.tsx`

- [ ] 58: A project holds applications and the environments they deploy to, such as development and production. Create one before your first application.

## `screens/Runtime.tsx`

- [ ] 358: Logs can hold sensitive data, so reading them needs its own permission (the Log Reader role), which your roles here don't include.
- [ ] 404: This component runs a ready-made image, so it has no builds. Edit it to build from source in Git instead.
- [ ] 661: This build never ran, so it has no logs or events. / The build hasn't started yet. Its logs appear once it's running.

## `screens/SecretAccessLog.tsx`

- [ ] 72: The workload audit is off, so accesses aren't recorded now, and an empty list doesn't mean nobody read the value. An Owner of the whole platform turns it on in Settings › Secrets. Entries from while it was on stay for as long as logs are kept.
- [ ] 79: The workload audit is being turned on or off, or couldn't be, so it isn't known whether accesses are recorded now. Settings › Secrets says which.
- [ ] 174: Who read or wrote this Secret's value in the secrets store, from its opt-in audit (Azure: Key Vault's diagnostic logs). Entries never hold a value.

## `screens/SecretEnv.tsx`

- [ ] 116: {…} Add secret variable The list offers the Secrets you can see in this Project or above it. Naming one needs permission to read its value, since the workload gets it; the server checks that on save. The key is one key of the Secret's value, typed here because values are never shown. The list of Secrets couldn't be read, so none can be added now. Those already named are kept.

## `screens/SecretFiles.tsx`

- [ ] 117: {…} Add secret file The list offers the Secrets you can see in this Project or above it. The key is one key of the Secret's value, typed here because values are never shown. The pod's node reads each value with the deployment's own identity, so the identity needs Secrets User on the Secret; naming it needs no role of yours. The list of Secrets couldn't be read, so none can be added now. Those already named are kept.

## `screens/Secrets.tsx`

- [ ] 81: Values delivered to workloads rest in the cluster encrypted: its store encrypts Secrets at rest, with a key on the same disk.
- [ ] 85: The cluster doesn't encrypt Secrets at rest, so values delivered to workloads sit unencrypted in its store.{…} The operations guide gives the steps to turn it on.
- [ ] 256: A deployment with its own identity and a Secrets role here reads the value at this path through the secrets store's own API and client libraries. It's a location, never a value.

## `screens/SecretsSettings.tsx`

- [ ] 57: The secrets store's own audit log of reads and writes of Secrets' values, by workloads with their own identity (Azure: Key Vault's diagnostic logs). Each entry names the deployment and the Secret, never a value. Every caller is recorded, Serendip's own checks too, which are most of the lines.
- [ ] 61: The entries reach the logs package when it's installed and are kept for as long as it keeps logs. Log Readers see a Secret's entries on its page.
- [ ] 99: Turn the workload audit off? The secrets store stops recording accesses. Entries already recorded stay for as long as logs are kept.
- [ ] 101: Turn the workload audit on for the whole platform? The secrets store records every read and write of a value from then on, which adds log lines for every Secret it holds. It takes about a minute to apply, with no restart.
- [ ] 143: A Secret's own page shows where its value is kept and who last wrote it. Deployments get an identity in their components' environment settings.

## `screens/Setup.tsx`

- [ ] 154: This Serendip isn't set up yet, so it installs nothing and nobody can sign in. To go on, enter the setup code that serendipd printed when it started. It's also in the file serendipd.db.setup-code beside its store (on an install by install.sh, /var/lib/serendip/serendipd.db.setup-code), which only serendipd's user and root can read.
- [ ] 313: An estimate from idle figures measured on reference hardware, not a promise: apps' real use can still run the machine out of memory.
- [ ] 436: Each service the platform needs, with the one recommended for this machine. A provider added to Serendip later is one more choice here.
- [ ] 554: Packages add features beyond the platform. Each shows what it uses at idle, measured on reference hardware. Ones that fit and are recommended for this machine start ticked; they can also be installed later, from Packages.
- [ ] 633: How people and machines reach this Serendip: the console at the domain, sign-in at identity.&lt;domain&gt; and apps at names under it, all over HTTPS. Serendip applies it once the platform is installed. It can be changed later, under Settings › Domain and certificates.
- [ ] 643: Looks the names up from this machine and compares them with its addresses, asks the CA's directory and tries the DNS provider's credentials. It changes nothing; the DNS records to make are shown with the results.
- [ ] 781: Nothing is installed until you confirm. Then Serendip installs the platform, which takes a few minutes, and you sign in as the administrator.
- [ ] 832: Shown only now. Save it in your password manager before you go on: Serendip doesn't keep it anywhere it can show it again.
- [ ] 911: Every platform service is ready, and the setup code no longer works. Sign in as the administrator you chose, then finish setting up: the currency for costs, and Serendip's own backup.
- [ ] 925: The console will be at {…}, sign-in at https://identity.{…}/. They answer once the certificates are issued and the gateway serves them, usually within a few minutes: Settings › Domain and certificates shows each step. The address you're using now keeps working on this machine.
- [ ] 940: Serendip is installing the platform services you chose. This usually takes a few minutes. A service that fails is retried; its reason is shown below to whoever holds the setup code.
- [ ] 1144: A restore was cut short / The restore stopped (backup {…}) : {…} / . Give the recovery kit to go on from where it stopped.
- [ ] 1152: The recovery kit is the text Serendip showed once when its platform backup was set up. It says where the backups are and holds the keys to read them. It's sent to this serendipd only, kept in memory for the restore, and never stored or logged.
- [ ] 1326: Serendip restores the backup made {…}: its store, the Secrets' values, and the people who sign in with their roles. Then serendipd starts again with it, paused, until an Owner reviews the restore and resumes. Apps' volumes come back from their own backups, chosen in that review.
- [ ] 1393: serendipd started again with the restored store. It's paused: it answers reads and changes nothing until an Owner of the platform signs in, reviews the restore and resumes.

## `screens/SetupFinish.tsx`

- [ ] 108: Serendip is installed. Two settings are left, kept in its store: the currency costs are shown in, and Serendip's own backup.
- [ ] 124: Backs up what Serendip needs to come back on a new machine: its store, the Secrets' values, the people who sign in and their roles. It needs a backup vault, and a recovery kit you save outside this cluster.
- [ ] 142: There's no backup vault yet. Add one under Create backup vault (its credentials are Secrets, made first through the API or serendip secrets create), then come back here: the banner on every page leads back.
- [ ] 177: Without it, nothing backs Serendip up. If this machine is lost, its people, roles and Secrets are lost with it, and every app's settings must be made again. Apps' volumes have their own backups, which don't bring these back. Skip it anyway Keep the backup
- [ ] 200: Chosen at setup: {…}. / Plain HTTP on this machine for now. Its steps, its certificates and the internal CA to trust in browsers are under Settings › Domain and certificates, where HTTPS can be changed at any time. Nothing here is needed to finish.

## `screens/Storage.tsx`

- [ ] 133: No app uses these now. They keep their files, and take up space, until someone deletes them. Deploying the app again attaches them.
- [ ] 528: Stop the app: the files agree with each other, but the app is down until the copy ends, for at most 30 minutes
- [ ] 588: Replace all of {…}'s files with a backup's? The backup is copied into new storage first, while the app keeps running / this volume stays as it is; only a complete copy takes its place, and the app restarts once. It's recorded as an approval, which your roles may approve at once.
- [ ] 720: Once a new backup is good, older scheduled ones beyond this number are deleted. Ones asked for by hand don't count.
- [ ] 882: Put this backup's files into a new volume? Choose a volume that a component in the same Project declares, in an Environment where it doesn't have one yet.
- [ ] 901: {…} isn't deployed to {…}, so the restore waits until it is. Deploy it after this: the app starts once its files are there.

## `screens/Templates.tsx`

- [ ] 36: A template creates an Application and its Components in one step, from a few parameters. Each resource is checked as if you made it by hand.
- [ ] 462: This template needs the {…} package, which isn't ready here. Serendip refuses to create from it until it is. See packages

## `screens/Topology.tsx`

- [ ] 72: The calls each component declares to others in this application. With live traffic on, each observed call is labelled with its requests per second and the share that failed; a dashed line is traffic nobody declared. / This is what's declared, not traffic that was observed.
- [ ] 172: 1 component isn't shown / {…} components aren't shown: your roles don't allow reading their metrics, so calls to or from them aren't either.

## `screens/VolumeFields.tsx`

- [ ] 20: Directories whose files are kept when the app restarts or is updated. Each Environment gets its own, so they never share data. An app with a volume needs a port, runs as one replica, and stops for a moment on every update.
- [ ] 24: None. What the app writes to its disk is gone when it restarts. {…} {…} Removing or renaming a volume here doesn't delete its data: it stays, unattached, until someone deletes it under Volumes. Most storage can't resize a volume once it's made, and its kind of storage can't change. Replicated storage needs the replicatedstorage package. Copies aren't a backup.
- [ ] 62: Empty keeps the component's size. Most storage can't resize a volume once it's made, and Serendip then refuses the change. An app with a volume runs at most one replica.
