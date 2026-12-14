# Verification: Spec 036, workload identity

Every acceptance criterion (1–16) is **PASS**. Each points to its
evidence below. The live runs were on three beds:

- **kind** (`serendip-t018`, kindnet): T004 to T011, T013 and T016;
- **the L480** (K3s 1.36.4, Cilium 1.20.5, one node): T014;
- **a K3s 1.36 + Cilium 1.20.5 container**, by `serendipd`'s own setup
  code in a harness: T012.

The evidence files are in `testdata/`. Each task's "Done as" in
`tasks.md` has the detail. No evidence file holds a test value: each
value was kept as its sha256 only and searched for after its run.

## The criteria

1. **Identity on and off: PASS.**
   - **Kind, T007** (`t007-1-identity.txt`):
     - each create's answer held its principal ID;
     - the pods had both ServiceAccount fields, the token, the CA, the
       label and the seven variables;
     - each OpenBao role binds one ServiceAccount, namespace and
       audience.
   - **Turned off:** the status cleared in 4 s. The ServiceAccount,
     OpenBao role, policy and assignment were each searched for and
     gone, and the template held neither field. The last identity's CA
     was swept.
   - **The roll, T016** (`t016-live.txt`, criterion 1): turning on an
     existing Deployment's identity gave the principal ID in the update's
     answer. It rolled the pods once (generation 1 to 2, one new
     ReplicaSet), and nothing more across two resyncs.
   - Also through MCP (criterion 10).
2. **Access follows role assignments: PASS.** Kind, T007
   (`t007-2-access.txt`), from inside the pod:
   - A was read over HTTPS with the CA, and B was 403;
   - assigning B gave read in 2 s, and removing it refused again in
     1 s. One resync is 30 s.
3. **No borrowing: PASS.** Kind, T007 (`t007-3-borrowing.txt`). Each of
   these was refused:
   - another Deployment's pod ("service account name not authorized");
   - the same Component in another Environment ("namespace not
     authorized");
   - a pod without an identity ("invalid audience").

   A token copied out of a pod was refused from 5 s after its pod was
   deleted, which is sooner than its expiry. What a copy can do until
   then is RP-214.
4. **Secret files: PASS.**
   - Kind, T009 (`t009-live.txt`): the file held the value 15 s after
     the role was assigned.
   - The L480, T014 (`t014-live.txt`): W and F, each with an identity,
     mounted A's `password`. Both files matched, and the namespace's
     only Secret was V's spec 026 variable.
   - T016 (`t016-live.txt`, criterion 10): a file added through MCP was
     delivered and matched.
5. **No value in the cluster store or Serendip: PASS.**
   - **Kind, T009:** 0 hits for 8 values in 26 to 28 dumps, with a
     positive control. The dumps covered the cluster's Secrets
     (decoded), ConfigMaps, events and workloads, the platform's objects,
     Serendip's database and WAL, `serendipd`'s logs and 12 API answers.
   - **The console, T013** (`t013-live.txt`): 24 page texts and 522
     requests held no trace of a marker value, and no request reached a
     `/value` route.
   - **The L480, T014:** the evidence, the results and `serendipd`'s
     journal held none of the test values.
   - **T016:** the store, its WAL and `serendipd`'s logs held none.
6. **Rotation: PASS.**
   - **Kind, T009:** the new value reached the same pod (no roll) in
     121 s at 2 m and in 54 s at 1 m. With refresh off, the old value
     stayed 245 s, until a restart.
   - **The L480, T014:** F's file had the new value 36 s after W's
     write, at 1 m.
   - **A pod's own read:** it saw the new value on its next read (T011,
     `t011-live.txt` line 53; T014, lines 223 and 260).
   - `status.secretFiles.valueChangedAt` shows when the value changed.
   - **The bound was corrected in T016.** A changed reference took about
     177 s at 2 m (`t016-live.txt`, criterion 10). That's past the
     documented "longer of the interval and about 90 s". T001's own
     134 s at 2 m was already past it. The driver reads again only on a
     kubelet republish once the interval has passed, so the bound is the
     interval plus about 90 s: 3m30s at 2 m. The condition's message,
     the console's hint, the docs, RP-098, RP-216 and `plan.md` now say
     so. Every figure measured is within the corrected bound.
7. **Honest status: PASS.** Kind, T009 (`t009-live.txt`). Each cause
   left the Deployment not Ready, named the Secret and key and no
   value, and cleared with only its fix:
   - the package not installed, then not ready;
   - `NotAuthorized` (added, removed, a second Secret);
   - `SecretHasNoValue` and `KeyNotFound`;
   - the Secrets capability down (OpenBao at 0), with the running pods
     left as they were;
   - `MountFailed`, after the fix;
   - `IdentityOff`.

   `NotFound` and `NeedsNewRelease` are unit tests only
   (`core/reconcile/secretfiles_test.go`). The delete guard keeps a named
   Secret, and a new Component has no older release.
8. **Role rules: PASS.**
   - **Unit tests** (T003, `api/spec036_api_test.go`
     `TestSpec036_WorkloadAssignments`; the `core/policy` table test):
     400 for another role, 422 for a dead principal and for an
     out-of-reach scope, and 403 (audited) without User Access
     Administrator.
   - **Live, T016** (`t016-live.txt`, criterion 8):
     - Contributor to a workload was 400;
     - a Secret and a Project in another Project were 422;
     - a principal ID no Deployment holds, and a Deployment's own ID,
       were 422;
     - the principal of an identity turned off was 422;
     - a Reader at `/` and a Contributor elsewhere were 403, each with
       an `audit_log` row (`deny: missing
       serendip/authorization/roleAssignments/write at Secret/…`);
     - Secrets User by the Owner was created.
   - **The console, T013:** only the two Secrets roles were offered for
     a workload.
9. **Delete and clean-up: PASS.**
   - **Deleting a Secret a file names, T016:** 409 "Secret … is used by
     Component t036z-w; remove that use first". No Approval was made, and
     the Secret stayed.
   - **Each delete, T016** (`t016-live.txt`, criterion 9): the
     Deployment, the Component (`--cascade`) and the Application
     (`--cascade`), each with an identity holding an assignment. After
     each, a search found no labelled ServiceAccount or
     SecretProviderClass, no OpenBao role or policy, and no assignment
     to the principal. Each Approval read Executed, CleanedUp and
     Verified. The CA ConfigMap went with the namespace's last identity.
   - **Deleting the Project** (`--cascade`): T007 (`t007-9-11.txt`),
     T009, T014 and T016 each left no namespace, identity object, OpenBao
     role or policy, or workload assignment.
10. **Parity: PASS.**
    - **API and CLI:** every live run (T007 to T016).
    - **Console, T013** (`t013-live.txt`, screenshots `t013-01` to
      `t013-24`):
      - the identity turned off (a warning first) and on (a new
        principal);
      - a role assigned from the Access link and removed;
      - a file added, changed and removed;
      - the status, the Secret page, the audit switch and the package's
        refresh.

      No value was shown.
    - **MCP, T016** (`t016-live.txt`, criterion 10), through `serendip
      mcp`:
      - a file reference added, changed and removed with
        `components_update`. The file was delivered, renamed in the same
        pod, then removed with its SecretProviderClass;
      - the identity turned off and on with `deployments_update`. Off
        left no debris; on gave a new principal ID in the answer;
      - the status read with `deployments_get`;
      - assignments read with `access_assignments_list`.
    - **By design:** role assignments are written by people only, so MCP
      has no `access_assignments_create` or `_delete` tool, for any
      principal (spec 018; the reference table in `docs/cli-and-mcp.md`).
      The secrets settings' PUT is Owner-only and not on MCP (T003).
11. **Idempotent: PASS.**
    - Kind, T007 (`t007-9-11.txt`): across 75 s (two resyncs), no
      ServiceAccount, ConfigMap, Deployment, binding, OpenBao role or
      policy, or Serendip record changed.
    - T009: the mount objects didn't change in 77 s.
    - T004: the real provider's second `EnsureWorkloadAccess` wrote
      nothing.
    - Unit tests: no provider or store write on an unchanged pass
      (`core/reconcile/deploymentidentity_test.go`).
12. **Lightweight: PASS.** The L480, T014 (`t014-live.txt`):
    - `serendipd`'s idle RSS was 40.8 MiB on spec 037 and 38.4 to
      40.3 MiB on spec 036, with the same resources;
    - without the package, no new pods (31 and 31);
    - the package costs 35 MiB and 5 millicores idle, and 40 MiB and 10
      millicores in use. `GET /v1/packages` shows that before install
      (samples in
      `profiles/edge-1/bench/results/2026-12-13-l480-secretfiles/`).
    - The API server's share can't be told apart from the node's drift
      (RP-215).
13. **Existing installs: PASS.** The L480, T014:
    - the upgrade from spec 037's build rolled only OpenBao, about 11 s
      without Secrets;
    - both data-plane Deployments kept their generation, pods and
      ReplicaSets;
    - V kept its pod and `secretEnvVersion`, and its variable still
      matched;
    - A's existing value became the baseline, not a write.

    The same held on kind (T005, T007, T010).
14. **TLS only: PASS.**
    - **Kind, T005** (`t005-live.txt`):
      - plain HTTP got 400 with no data;
      - HTTPS with Serendip's CA worked, with the certificate checked;
      - another CA or the system CAs failed (curl exit 60);
      - `serendipd` read and wrote over TLS;
      - a forced renewal had no outage in 72 probes.
    - **The L480, T014:**
      - plain HTTP got 400;
      - the system CAs failed, and Serendip's CA verified;
      - a forced renewal reached the pods in 19 s, and all 76 probes
        (the pod, `serendipd`, the mount) passed.
    - **Mounts over TLS:** T008, T009 and T014.
15. **Workloads writing values: PASS.**
    - **Kind, T010** (`t010-live.txt`):
      - W (Officer) wrote through OpenBao, and it was noticed 7 s later;
      - the value route returned it;
      - V (a spec 026 variable) had it in a new pod 12 s after the
        write;
      - W's delete, metadata delete and destroy were 403, and V (User)
        couldn't write.
    - **The L480, T014:** the same. The write was noticed in 21 s, and
      F's write was 403.
16. **Opt-in audit: PASS.**
    - **Kind, T011** (`t011-live.txt`):
      - off by default, with no audit line in 24 h;
      - on, each read and write gave one entry naming its role, with no
        value in any log;
      - a Log Reader read the entries from OpenObserve with the
        Deployments named;
      - off stopped them;
      - a Contributor and a Reader got 403 on the settings, each
        audited.
    - **The L480, T014:** the same. The cost per read was +0.50 ms of
      OpenBao CPU, +2.2 ms of latency and 3.87 KB of log (RP-225).

## Not live (unit tests only)

- `NotFound` and `NeedsNewRelease` for secret files (criterion 7, as
  above).
- cert-manager's API missing (404) on a fresh install (T005). No second
  full-platform cluster fits beside `serendip-t018`.

## Changes to the plan, by task

All are recorded in `plan.md` and the risk register:

- **T001:** the live checks ("Checked live in T001").
- **T007:** decision 3, both ServiceAccount fields set and omitted
  together (RP-212).
- **T008:** the poll interval is 60 s to 1 h.
- **T009:** decision 5's order.
- **T010:** decision 14, every unrecorded version counts (RP-224).
- **T011:** decision 15, a Secret's access log, and every caller
  audited (RP-225).
- **T016:** the file refresh bound is the interval plus about 90 s.

## The suite (T016, 2026-12-14)

- `go vet ./...` is clean, and `go test ./...` passes (53 packages).
- `check-imports.sh` is clean.
- `corepack pnpm typecheck`, `test` (373 tests in 25 files) and `build`
  pass. The first load is 162.2 of 176 KiB.
- `contract-guardian` passed T016's change, the corrected refresh bound.
  Its one finding (the interval's validation error) is fixed.
