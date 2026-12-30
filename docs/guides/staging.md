# The staging cluster

Serendip's own private test installation: **https://stage.serendipinfra.com**, on five Google Cloud
machines, with a real domain and Let's Encrypt certificates. It's for trying a build before real
machines get it. Use test people only.

- **stage-1** is the main machine: the control plane, `serendipd` and the gateway (10.77.0.10).
- **stage-2 to stage-5** are workers. They can be off.
- **No machine has a public address.** The names resolve to 10.77.0.10, which only answers inside the
  network, so a browser needs Tailscale or a tunnel (below). The ways in are Tailscale, for its owner's own
  devices, and SSH through Google's IAP.

It's deleted by **2027-03-05**, before the Google trial ends.

## After restarting your PC

1. **Tailscale:** its icon near the clock must say Connected. If it doesn't, open Tailscale and connect.
2. **Is it on?** On weekdays from 09:00 to 19:00 (Sri Lanka time) stage-1 is on by itself: go to step 4.
3. **Otherwise start it,** in Git Bash:

   ```
   cd /d/serendip-infra
   source /d/t032/env.sh; unset ZONE     # this PC's gcloud setup
   scripts/staging.sh up                 # stage-1 only; "up 5" for all five
   ```

   Give it a minute or two.
4. **Open https://stage.serendipinfra.com** and sign in as `admin`. The password is in
   `D:\t040\stage\admin-password.txt`.
5. **When you're done** outside those hours: `scripts/staging.sh down`. It all stops at 19:00 anyway.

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

`gcloud` must be signed in to the project. Then, from the repository:

| Command | What it does |
|---|---|
| `scripts/staging.sh status` | What runs, and an estimate of the cost so far |
| `scripts/staging.sh up` | Starts the main machine |
| `scripts/staging.sh up 3` | The main machine and two workers |
| `scripts/staging.sh down 1` | Stops the workers |
| `scripts/staging.sh down` | Stops everything |
| `scripts/staging.sh delete --yes` | Deletes the machines, their data, the network and the schedule |

By itself, Google starts the main machine on weekdays at 09:00 and stops all five every day at 19:00,
Sri Lanka time. Workers only start by hand. All five on cost about $0.46 an hour. Stopped machines
still cost their disks.

A stopped worker shows as not Ready, and Home says it's unhealthy: that's expected. It comes back by
itself when it starts.

**An app on a stopped worker stays down when most of the machines are off.** Kubernetes then takes it
for a network fault and moves nothing. Start the workers (`up 5`), or make the app move to a machine
that runs, on stage-1:

```
sudo k3s kubectl get pods -A -o wide          # finds the pod and its namespace
sudo k3s kubectl delete pod -n <namespace> <pod> --force
```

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
   stage-5 on `localhost:2245`.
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
keeps 7. Sign-in and Secrets stop for about 15 seconds. If the machines are off at 10:00, there's no backup until they're on.
Apps' volumes aren't in it.

- **The recovery kit** opens every backup, and every Secret in it. Keep it in a password manager, not only on the PC, and never in this repository.
- **When staging is deleted,** empty and delete the bucket, and revoke the R2 token `serendip-stage-backup`.

## Certificates

Let's Encrypt checks the domain through Cloudflare's DNS, so nothing has to reach the cluster from
outside. The token is limited to the one zone; revoke it at Cloudflare when staging is deleted, and
remove the records `stage` and `*.stage`.
