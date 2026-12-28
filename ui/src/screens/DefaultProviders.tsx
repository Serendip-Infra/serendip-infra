// Which software provides each service Serendip needs (spec 035 T035). The
// default is a choice on record: what's installed isn't replaced by it.
import { useState } from "react";
import { apiList } from "../api/client";
import type { Capability, Provider } from "../api/types";
import { DialogForm } from "../components/DialogForm";
import { SelectField } from "../components/Field";
import { Guarded } from "../components/Guarded";
import { RequestError } from "../components/RequestError";
import { say } from "../components/Small";
import { LoadingState } from "../components/States";
import { usePoll } from "../hooks/usePoll";
import { sentence, serviceName } from "../lib/packages";
import { Failure, useWrite } from "./common";
import { scrollable } from "../lib/scrollable";

const title = (c: Capability) => c.spec.title ?? serviceName(c.metadata.name);

/** One that isn't in the list was registered with no description: the server takes it. */
const choosable = (p: Provider | undefined) => !p?.spec.availability || p.spec.availability === "built";

/** Why a capability's default can't be changed, or undefined when it can. The server checks again. */
export function changeRefusal(c: Capability, providers: Provider[]): string | undefined {
  if (c.spec.chosenAt === "bootstrap") return "Chosen when the cluster was made.";
  if (!others(c, providers).some((o) => o.choosable)) return "Nothing else is built yet.";
  return undefined;
}

function others(c: Capability, providers: Provider[]) {
  return (c.spec.providers ?? [])
    .filter((name) => name !== c.spec.default)
    .map((name) => {
      const p = providers.find((x) => x.metadata.name === name);
      return { name, choosable: choosable(p), word: p?.spec.availability === "planned" ? "planned" : p?.spec.availability === "rejected" ? "not chosen" : undefined };
    });
}

export function DefaultProviders({ canChange }: { canChange: boolean | undefined }) {
  const caps = usePoll((s) => apiList<Capability>("/v1/capabilities", s), 60_000, "default-capabilities");
  const provs = usePoll((s) => apiList<Provider>("/v1/providers", s), 60_000, "default-providers");
  const [changing, setChanging] = useState<Capability>();
  const error = caps.error ?? provs.error;
  // A package has one provider, and its own place above.
  const list = (caps.data ?? []).filter((c) => c.spec.required);
  if (!error && caps.data && list.length === 0) return null;
  return (
    <section className="section" aria-labelledby="pkgs-defaults">
      <h2 id="pkgs-defaults" className="section-title">
        Default providers
      </h2>
      {error ? (
        <RequestError error={error} what="default providers" />
      ) : !caps.data || !provs.data ? (
        <LoadingState what="default providers" />
      ) : (
        <div className="table-wrap" ref={scrollable}>
          <table className="table" aria-label="Default providers">
            <thead>
              <tr>
                <th scope="col">Service</th>
                <th scope="col">Default</th>
                <th scope="col">Others</th>
                <th scope="col">
                  <span className="visually-hidden">Change</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((c) => {
                const now = provs.data!.find((p) => p.metadata.name === c.spec.default);
                const why = changeRefusal(c, provs.data!);
                return (
                  <tr key={c.metadata.id}>
                    <td>{title(c)}</td>
                    <td>
                      <span translate="no">{c.spec.default ?? "None"}</span>
                      {now?.spec.summary && <span className="cell-detail">{sentence(now.spec.summary)}</span>}
                    </td>
                    <td>
                      {others(c, provs.data!)
                        .map((o) => (o.word ? `${o.name} (${o.word})` : o.name))
                        .join(", ") || "None"}
                    </td>
                    <td>
                      <Guarded allowed={why ? false : canChange} label="Change" reason={why ?? "Your roles don't allow changing it."}>
                        <button type="button" className="button" aria-label={`Change the default for ${title(c)}`} onClick={() => setChanging(c)}>
                          Change
                        </button>
                      </Guarded>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {changing && (
        <ChangeDefault
          capability={changing}
          options={others(changing, provs.data ?? []).filter((o) => o.choosable).map((o) => o.name)}
          onDone={() => {
            setChanging(undefined);
            caps.refresh();
          }}
          onCancel={() => setChanging(undefined)}
        />
      )}
    </section>
  );
}

function ChangeDefault({ capability: c, options, onDone, onCancel }: { capability: Capability; options: string[]; onDone: () => void; onCancel: () => void }) {
  const [provider, setProvider] = useState(options[0] ?? "");
  const w = useWrite();
  const path = `/v1/capabilities/${encodeURIComponent(c.metadata.name)}/default`;
  const body = { provider };
  return (
    <DialogForm
      title={`Default provider for ${title(c)}`}
      submit="Change default"
      busyLabel="Saving…"
      busy={w.busy}
      failure={w.failure && <Failure error={w.failure} what="The default wasn't changed." />}
      request={{ method: "PUT", path, body }}
      onSubmit={() =>
        void w.run("PUT", path, body, () => {
          say(`${provider} is the default now`);
          onDone();
        })
      }
      onCancel={onCancel}
    >
      <SelectField id="default-provider" label="Default" value={provider} onChange={(e) => setProvider(e.target.value)} options={options.map((o) => ({ value: o, label: o }))} />
      <p>This records the choice only. Nothing is installed, moved or stopped.</p>
    </DialogForm>
  );
}
