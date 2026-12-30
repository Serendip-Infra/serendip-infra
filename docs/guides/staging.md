# The staging cluster

Serendip's own private test installation: **https://stage.serendipinfra.com**, on seven Google Cloud
machines, with a real domain and Let's Encrypt certificates. It's for trying a build before real
machines get it. Use test people only.

- **stage-1** is the main machine: the control plane, `serendipd` and the gateway (10.77.0.10).
- **stage-2 to stage-7** are workers. They can be off. The last two are small: 1 processor and 4 GB.
- **No machine has a public address.** The names resolve to 10.77.0.10, which only answers inside the
  network, so a browser needs Tailscale or a tunnel (below). The ways in are Tailscale, for its owner's own
  devices, and SSH through Google's IAP.

It's deleted by **2027-03-05**, before the Google trial ends (about 2027-03-07; $293.09 of $300 was left on 2026-12-30).

## After restarting your PC

1. **Tailscale:** its icon near the clock must say Connected. If it doesn't, open Tailscale and connect.
2. **Start it with the button:** in the private GitHub repository `Yasindu007/serendip-stage-button`, Actions → *Start staging* → **Run
   workflow**. It works from a phone too. The site answers about 4 minutes later: go to step 4.
3. **Or from this PC,** in Git Bash:

   ```
   cd /d/serendip-infra
   source /d/t032/env.sh; unset ZONE     # this PC's gcloud setup
   scripts/staging.sh scale 7            # or 5, 3, 1: see below
   ```

   Give it a minute or two.
4. **Open https://stage.serendipinfra.com** and sign in as `admin`. The password is in
   `D:\t040\stage\admin-password.txt`.
5. **When you're done:** nothing, the *Stop staging* button, or `scripts/staging.sh scale 0`. It turns itself off when nobody uses it, and at 19:00.

No SSH tunnel is needed. If a staging machine restarts, there's nothing to do: Serendip and Tailscale
start with it.

**If the page doesn't open:**

| What you see | What to do |
|---|---|
| It loads forever, or times out | Check that stage-1 is RUNNING (`scripts/staging.sh status`), then that Tailscale is connected |
| 502, 503 or a refused connection | It's still starting: wait a minute and reload |
| `gcloud` isn't found | Run the `source` line of step 3 in the same window |
| Google asks you to sign in | Run `gcloud auth login`, then step 3 again |

## Turning it on and off

In Git Bash, once per window:

```
cd /d/serendip-infra
source /d/t032/env.sh; unset ZONE
```

Then, whatever runs now:

| Command | What's on afterwards | About, an hour |
|---|---|---|
| `scripts/staging.sh scale 7` | All seven, the normal size | $0.61 |
| `scripts/staging.sh scale 5` | stage-1 to stage-5 | $0.50 |
| `scripts/staging.sh scale 3` | stage-1 to stage-3 | $0.30 |
| `scripts/staging.sh scale 1` | stage-1 only: the smallest that works | $0.13 |
| `scripts/staging.sh scale 0` | Nothing. Only the disks cost, about $27 a month | $0.04 |
| `scripts/staging.sh status` | Shows what runs, and an estimate of the cost so far | |
| `scripts/staging.sh delete --yes` | **Deletes** the machines, their data, the network and the schedule | |

`scale 7` brings everything back after any of the others, `scale 0` included. The prices are worked out from Google's price list
(2026-12-30). Downloads come on top, at $0.045 a GB: a new build or a new machine downloads a few. Checked against Google's daily costs, the
sums came within 5%. Google's own page is a day or two late.

**By itself:**

| When | What happens |
|---|---|
| Somebody uses the site | The workers start, up to the size you last chose with `scale` |
| Nobody has used it for an hour | Apps move to stage-1, and the workers stop |
| Nobody has used it for four hours | stage-1 stops too |
| Every day at 19:00, Sri Lanka time | Everything stops |

**When everything is off, opening the site doesn't start it:** nothing is on to notice. Use a button or `scale 7`.
A console tab in front counts as use; one in the background doesn't.

A stopped worker shows as not Ready, and Home says it's unhealthy: that's expected. Its apps start on a machine that's on within a few
minutes, and it takes apps again when it's back. An app with a volume on it waits for it.

**The program that does this** is `scripts/staging-idle.py`, on stage-1. What it did: `sudo journalctl -u staging-idle`. To put a new
version there, with Tailscale on: `scripts/staging.sh idle`. The times are in `/etc/default/staging-idle` (`WORKERS_AFTER` and
`ALL_AFTER`, in minutes); to turn it off, `sudo systemctl disable --now staging-idle`. For this stage-1 has a Google account that can
start, stop and look at the six workers, and nothing else.

**The buttons** are in the private repository `Yasindu007/serendip-stage-button`, under Actions. Pick one, then **Run workflow**:

| Button | What it does |
|---|---|
| *Start staging* | Starts stage-1. The workers start when you open the site |
| *Start all seven* | Starts every machine at once |
| *Stop staging* | Stops every machine now, whoever is using it |
| *Status* | Shows which machines are on: open the run to see it |

They don't change the size you last chose with `scale`: saving a size needs the right to change a machine's metadata, which can also add an SSH
key to it. Deleting stays on this PC too.

The buttons may start, stop and look at the seven machines, nothing else. No key is stored: Google checks the token GitHub signs for each run,
and accepts only that repository's main branch, started by hand. Whoever may write to the repository can press them. They were set up by
`scripts/staging.sh button Yasindu007/serendip-stage-button`; `delete` takes the permission away, and the repository is then deleted by hand.

## Opening it

**With Tailscale** (since 2026-12-30): on a device signed in to the same Tailscale network, open
https://stage.serendipinfra.com while stage-1 is on. On Linux, `tailscale set --accept-routes` first.
stage-1 is `serendip-stage` there, and announces one route, `10.77.0.10/32`: its own address. To set
it up again: install Tailscale from its package repository, run `sudo tailscale up
--hostname=serendip-stage --advertise-routes=10.77.0.10/32 --accept-dns=false`, open the link it
prints, and allow the route in Tailscale's admin console. Those devices also reach stage-1's other
ports (SSH, the Kubernetes API, the kubelet, the agent channel), each with its own sign-in or key,
unless a Tailscale access rule says otherwise. When staging is deleted, remove `serendip-stage` there.

**Without it, through a tunnel** (only needed on a device without Tailscale):

1. `scripts/staging.sh tunnel` keeps SSH to the machines open: stage-1 is `localhost:2241`, up to
   stage-7 on `localhost:2247`.
2. Forward the gateway through stage-1, and start a browser that finds the names there:

   ```
   ssh -p 2241 -N -L 18443:10.77.0.10:443 ubuntu@localhost
   chrome --user-data-dir=<an empty folder> --host-resolver-rules="MAP stage.serendipinfra.com 127.0.0.1:18443, MAP *.stage.serendipinfra.com 127.0.0.1:18443"
   ```

3. Open https://stage.serendipinfra.com in that browser. The certificate is a real one, so there's no
   warning.

## Putting a new build on it

1. Build it: `scripts/release-preview.sh --base-url http://127.0.0.1:8099`.
2. Copy `dist/<tag>/` to stage-1 and serve it there:
   `python3 -m http.server 8099 --bind 127.0.0.1`.
3. Follow "Moving an install to another release" in `../architecture/operations.md`. Sign-in and the
   console stop for under a minute.

## Backups

Serendip backs itself up every day at 10:00 (Sri Lanka time) to the Cloudflare R2 bucket `serendip-stage-backup`, vault `stage-r2-2`, and
keeps 7. Sign-in and Secrets stop for about 15 seconds. If staging is off at 10:00, there's no backup that day.
Apps' volumes aren't in it.

- **The recovery kit** opens every backup, and every Secret in it. Keep it in a password manager, not only on the PC, and never in this repository.
- **When staging is deleted,** empty and delete the bucket, and revoke the R2 token `serendip-stage-backup`.

## Certificates

Let's Encrypt checks the domain through Cloudflare's DNS, so nothing has to reach the cluster from
outside. The token is limited to the one zone; revoke it at Cloudflare when staging is deleted, and
remove the records `stage` and `*.stage`.
