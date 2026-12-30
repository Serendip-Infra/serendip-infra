# The staging cluster

Serendip's own private test installation: **https://stage.serendipinfra.com**, on five Google Cloud
machines, with a real domain and Let's Encrypt certificates. It's for trying a build before real
machines get it. Use test people only.

- **stage-1** is the main machine: the control plane, `serendipd` and the gateway (10.77.0.10).
- **stage-2 to stage-5** are workers. They can be off.
- **No machine has a public address.** The names resolve to 10.77.0.10, which only answers inside the
  network, so a browser needs a tunnel (below). The one way in is SSH through Google's IAP.

It's deleted by **2027-03-05**, before the Google trial ends.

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

A stopped worker shows as not Ready, and comes back by itself when it starts. An app that ran there
moves to another machine after about five minutes.

## Opening it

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

## Certificates

Let's Encrypt checks the domain through Cloudflare's DNS, so nothing has to reach the cluster from
outside. The token is limited to the one zone; revoke it at Cloudflare when staging is deleted, and
remove the records `stage` and `*.stage`.
