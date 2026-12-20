import { apiList } from "../api/client";
import type { Component, ComponentVolume, Environment, Volume, VolumeStorage } from "../api/types";
import { SelectField, TextField } from "../components/Field";
import { Icon } from "../components/Icon";
import { StatusText } from "../components/Status";
import { usePoll } from "../hooks/usePoll";
import { Link } from "../lib/router";
import { backupWords, bytesText, emptyOverride, maxVolumes, newVolumeRow, protectionText, restoreWords, storageOptions, storageWords, unitOptions, volumePath, type OverrideFields, type SizeOverrides, type VolumeRow } from "../lib/volumes";

// Volumes (spec 032) on the Component and Deployment pages and forms. The
// pages about volumes themselves are in Storage.tsx, which loads on demand.

/** VolumesEditor edits the volumes a Component declares. errors are lib/volumes volumeErrors. */
export function VolumesEditor({ rows, onChange, errors }: { rows: VolumeRow[]; onChange: (rows: VolumeRow[]) => void; errors: Record<string, string> }) {
  const set = (key: number, patch: Partial<VolumeRow>) => onChange(rows.map((r) => (r.rowKey === key ? { ...r, ...patch } : r)));
  const err = (k: string) => (errors[k] ? { error: errors[k] } : {});
  return (
    <fieldset>
      <legend>Volumes</legend>
      <p className="field-hint">
        Directories whose files are kept when the app restarts or is updated. Each Environment gets its own, so they never share data. An app with a volume needs a port, runs
        as one replica, and stops for a moment on every update.
      </p>
      <div className="rows">
        {rows.length === 0 && <p className="field-hint">None. What the app writes to its disk is gone when it restarts.</p>}
        {rows.map((r, i) => (
          <div className="row" key={r.rowKey}>
            <TextField id={`vol-${r.rowKey}-name`} label="Volume name" value={r.name} onChange={(e) => set(r.rowKey, { name: e.target.value })} {...err(`${i}-name`)} />
            <TextField id={`vol-${r.rowKey}-path`} label="Directory" mono value={r.mountPath} onChange={(e) => set(r.rowKey, { mountPath: e.target.value })} {...err(`${i}-path`)} />
            <TextField id={`vol-${r.rowKey}-size`} label="Size" inputMode="decimal" value={r.size} onChange={(e) => set(r.rowKey, { size: e.target.value })} {...err(`${i}-size`)} />
            <SelectField id={`vol-${r.rowKey}-unit`} label="Unit" value={r.unit} onChange={(e) => set(r.rowKey, { unit: e.target.value })} options={unitOptions(r.unit)} />
            <SelectField id={`vol-${r.rowKey}-storage`} label="Storage" value={r.storage} onChange={(e) => set(r.rowKey, { storage: e.target.value as VolumeStorage })} options={storageOptions} />
            <button type="button" className="button" aria-label={`Remove volume ${r.name || i + 1} from this form`} onClick={() => onChange(rows.filter((x) => x.rowKey !== r.rowKey))}>
              Remove
            </button>
          </div>
        ))}
        {rows.length < maxVolumes && (
          <div>
            <button type="button" className="button" onClick={() => onChange([...rows, newVolumeRow()])}>
              <Icon name="plus" /> Add volume
            </button>
          </div>
        )}
        <p className="field-hint">
          Removing or renaming a volume here doesn't delete its data: it stays, unattached, until someone deletes it under <Link to="/volumes">Volumes</Link>. Most storage can't
          resize a volume once it's made, and its kind of storage can't change. Replicated storage needs the replicatedstorage <Link to="/packages">package</Link>. Copies
          aren't a backup.
        </p>
      </div>
    </fieldset>
  );
}

/** VolumeSizesEditor sets one Environment's own sizes and storage for the Component's volumes. */
export function VolumeSizesEditor({ where, volumes, sizes, onChange, errors }: { where: string; volumes: ComponentVolume[]; sizes: SizeOverrides; onChange: (s: SizeOverrides) => void; errors: Record<string, string> }) {
  if (volumes.length === 0) return null;
  const set = (name: string, patch: Partial<OverrideFields>) => onChange({ ...sizes, [name]: { ...emptyOverride, ...sizes[name], ...patch } });
  return (
    <fieldset>
      <legend>Volumes for {where}</legend>
      <p className="field-hint">Empty keeps the component's size. Most storage can't resize a volume once it's made, and Serendip then refuses the change. An app with a volume runs at most one replica.</p>
      <div className="rows">
        {volumes.map((v) => (
          <div className="row" key={v.name}>
            <TextField
              id={`vsize-${v.name}`}
              label={`Size of ${v.name}`}
              inputMode="decimal"
              value={sizes[v.name]?.size ?? ""}
              onChange={(e) => set(v.name, { size: e.target.value })}
              {...(errors[v.name] ? { error: errors[v.name] } : {})}
            />
            <SelectField id={`vunit-${v.name}`} label={`Unit for ${v.name}`} value={sizes[v.name]?.unit ?? "GiB"} onChange={(e) => set(v.name, { unit: e.target.value })} options={unitOptions(sizes[v.name]?.unit ?? "GiB")} />
            <SelectField
              id={`vstorage-${v.name}`}
              label={`Storage of ${v.name}`}
              value={sizes[v.name]?.storage ?? ""}
              onChange={(e) => set(v.name, { storage: e.target.value as VolumeStorage | "" })}
              options={[{ value: "", label: "As the component" }, ...storageOptions]}
            />
            <p className="field-hint">
              The component's is {bytesText(v.sizeBytes)} of {v.storage ?? "local"} storage, at {v.mountPath}.
            </p>
          </div>
        ))}
      </div>
    </fieldset>
  );
}

/** VolumeSummary is one Environment's volume in a line: its storage or restore, and its backups. */
export function VolumeSummary({ v, now }: { v: Volume; now: Date }) {
  const storage = storageWords(v);
  const restore = restoreWords(v);
  const b = backupWords(v, now);
  const first = restore && restore.kind !== "ok" ? restore : storage;
  return (
    <>
      <Link to={volumePath(v.metadata.id)}>{bytesText(v.spec.sizeBytes)}</Link> <StatusText kind={first.kind}>{first.word}</StatusText> <StatusText kind={b.kind}>{b.word}</StatusText>
    </>
  );
}

/** ComponentVolumes: what a Component declares, and the Volume each Environment has for it, unattached ones too. */
export function ComponentVolumes({ comp, now }: { comp: Component; now: Date }) {
  const declared = comp.spec.volumes ?? [];
  const all = usePoll((s) => apiList<Volume>("/v1/volumes", s), 10_000, "comp-volumes");
  const envs = usePoll((s) => apiList<Environment>("/v1/environments", s), 60_000, "comp-volume-envs");
  const mine = (all.data ?? []).filter((v) => v.spec.component === comp.metadata.id);
  if (declared.length === 0 && mine.length === 0) return null;
  const envName = (id: string | undefined) => envs.data?.find((e) => e.metadata.id === id)?.metadata.name ?? id ?? "";
  return (
    <section className="section" aria-labelledby="comp-volumes">
      <h2 id="comp-volumes" className="section-title">
        Volumes
      </h2>
      {declared.length > 0 && (
        <div className="table-wrap">
          <table className="table">
            <caption className="visually-hidden">Declared volumes</caption>
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Directory</th>
                <th scope="col">Size</th>
                <th scope="col">Storage</th>
              </tr>
            </thead>
            <tbody>
              {declared.map((v) => (
                <tr key={v.name}>
                  <td>{v.name}</td>
                  <td className="mono" translate="no">
                    {v.mountPath}
                  </td>
                  <td>{bytesText(v.sizeBytes)}</td>
                  <td>{v.storage === "replicated" ? "Replicated" : "Local"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {all.error ? (
        <p className="field-hint">The volumes each Environment has couldn't be read: {all.error.message}</p>
      ) : mine.length === 0 ? (
        all.data && <p className="field-hint">No Environment has one yet. Each gets its own when the component is deployed there.</p>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <caption className="visually-hidden">Each Environment's volumes</caption>
            <thead>
              <tr>
                <th scope="col">Volume</th>
                <th scope="col">Environment</th>
                <th scope="col">In use</th>
                <th scope="col">Protection from node loss</th>
                <th scope="col">Backup</th>
              </tr>
            </thead>
            <tbody>
              {mine.map((v) => {
                const b = backupWords(v, now);
                return (
                  <tr key={v.metadata.id}>
                    <td>
                      <Link to={volumePath(v.metadata.id)}>{v.spec.name ?? v.metadata.name}</Link>
                    </td>
                    <td>{envName(v.spec.environment)}</td>
                    <td>{v.status.attachedTo ? "Yes" : "Unattached"}</td>
                    <td>{protectionText(v)}</td>
                    <td>
                      <StatusText kind={b.kind}>{b.word}</StatusText>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
