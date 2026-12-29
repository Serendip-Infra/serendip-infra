// Making a template and publishing a version of it (spec 035 T035). A
// version is a document: parameters people answer, and the apps they make.
// The server checks all of it by rendering it once.
import { useState } from "react";
import { apiFetch, apiList, isShown, type ApiError, type NetworkError } from "../api/client";
import type { Project, Template, TemplateVersion } from "../api/types";
import { DialogForm } from "../components/DialogForm";
import { SelectField, TextAreaField, TextField } from "../components/Field";
import { RequestError } from "../components/RequestError";
import { say } from "../components/Small";
import { usePermissions, usePermissionsAt } from "../hooks/usePermissions";
import { usePoll } from "../hooks/usePoll";
import { action } from "../lib/permissions";
import { exampleVersion, templateTitle, versionDocument, versionLabel, versionText } from "../lib/template";
import { dnsLabelError, Failure, useWrite } from "./common";

const templatesApi = "/v1/templates";
export const versionsApi = (id: string) => `${templatesApi}/${encodeURIComponent(id)}/versions`;

/** The places the caller may keep a template: the whole platform, or a Project. */
export function useTemplatePlaces(): { places: Array<{ value: string; label: string }>; may: boolean | undefined } {
  const write = action("Template", "write");
  const all = usePermissions({}).can(write);
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "template-projects");
  const at = usePermissionsAt((projects.data ?? []).map((p) => ({ kind: "Project", id: p.metadata.id })));
  const mine = (projects.data ?? []).map((p) => ({ p, can: at(p.metadata.id)(write) }));
  const places = [...(all ? [{ value: "", label: "The whole platform" }] : []), ...mine.filter((x) => x.can).map((x) => ({ value: x.p.metadata.id, label: `Only ${x.p.metadata.name}` }))];
  const waiting = all === undefined || (!projects.data && !projects.error) || mine.some((x) => x.can === undefined);
  return { places, may: places.length > 0 ? true : waiting ? undefined : false };
}

export function NewTemplate({ places, onDone, onCancel }: { places: Array<{ value: string; label: string }>; onDone: (t: Template) => void; onCancel: () => void }) {
  const [title, setTitle] = useState("");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [owner, setOwner] = useState(places[0]?.value ?? "");
  const [touched, setTouched] = useState(false);
  const w = useWrite();
  const nameError = touched ? dnsLabelError(name, "name") : undefined;
  const body = {
    metadata: { name, ...(owner ? { ownerRefs: [{ kind: "Project", id: owner }] } : {}) },
    spec: { ...(title.trim() ? { displayName: title.trim() } : {}), ...(description.trim() ? { description: description.trim() } : {}) },
  };
  return (
    <DialogForm
      title="New template"
      submit="Make template"
      busyLabel="Saving…"
      busy={w.busy}
      failure={w.failure && <Failure error={w.failure} what="The template wasn't made." />}
      request={{ method: "POST", path: templatesApi, body }}
      onSubmit={() => {
        setTouched(true);
        if (dnsLabelError(name, "name")) return;
        void w.run<Template>("POST", templatesApi, body, (t) => {
          say("Template made");
          onDone(t);
        });
      }}
      onCancel={onCancel}
    >
      <TextField id="template-name" label="Name" mono value={name} onChange={(e) => setName(e.target.value)} {...(nameError ? { error: nameError } : {})} required />
      <TextField id="template-title" label="Title (optional)" hint="What people see in the list." value={title} onChange={(e) => setTitle(e.target.value)} />
      <TextField id="template-description" label="What it makes (optional)" value={description} onChange={(e) => setDescription(e.target.value)} />
      <SelectField id="template-owner" label="Belongs to" value={owner} onChange={(e) => setOwner(e.target.value)} options={places} />
      <p className="field-hint">Next, publish its first version.</p>
    </DialogForm>
  );
}

/** Changes a template's name, title and what it says it makes. Its versions aren't touched. */
export function EditTemplate({ template, onDone, onCancel }: { template: Template; onDone: () => void; onCancel: () => void }) {
  const [opened] = useState(template); // the version the person saw, whatever a poll brings
  const [title, setTitle] = useState(opened.spec.displayName ?? "");
  const [name, setName] = useState(opened.metadata.name);
  const [description, setDescription] = useState(opened.spec.description ?? "");
  const w = useWrite();
  const nameError = dnsLabelError(name, "name");
  const path = `${templatesApi}/${encodeURIComponent(opened.metadata.id)}`;
  const body = { metadata: { ...opened.metadata, name }, spec: { ...opened.spec, displayName: title.trim(), description: description.trim() } };
  return (
    <DialogForm
      title={`Edit ${templateTitle(opened)}`}
      submit="Save template"
      busyLabel="Saving…"
      busy={w.busy}
      failure={w.failure && <Failure error={w.failure} what="The template wasn't changed." />}
      request={{ method: "PUT", path, body }}
      onSubmit={() => {
        if (nameError) return;
        void w.run<Template>("PUT", path, body, () => {
          say("Template saved");
          onDone();
        });
      }}
      onCancel={onCancel}
    >
      <TextField id="template-name" label="Name" mono value={name} onChange={(e) => setName(e.target.value)} {...(nameError ? { error: nameError } : {})} required />
      <TextField id="template-title" label="Title (optional)" hint="What people see in the list." value={title} onChange={(e) => setTitle(e.target.value)} />
      <TextField id="template-description" label="What it makes (optional)" value={description} onChange={(e) => setDescription(e.target.value)} />
      <p className="field-hint">Its versions and the apps made from it stay as they are.</p>
    </DialogForm>
  );
}

/** Publishes a version, starting from this template's latest or another template's. */
export function PublishVersion({ template, versions, onDone, onCancel }: { template: Template; versions: TemplateVersion[]; onDone: () => void; onCancel: () => void }) {
  const id = template.metadata.id;
  const latest = versions.find((v) => v.latest) ?? versions.at(-1);
  const templates = usePoll((s) => apiList<Template>(templatesApi, s), 60_000, "publish-templates");
  const [label, setLabel] = useState("");
  const [from, setFrom] = useState(latest ? id : "");
  const [text, setText] = useState(latest ? versionText(latest) : exampleVersion);
  const [touched, setTouched] = useState(false);
  const [unread, setUnread] = useState<ApiError | NetworkError>();
  const w = useWrite();
  const doc = versionDocument(text);
  const labelError = !touched ? undefined : !versionLabel.test(label.trim()) ? "For example 1.0. Letters, digits, dots, hyphens and underscores." : versions.some((v) => v.spec.version === label.trim()) ? "That version is published already. Choose another." : undefined;
  const path = versionsApi(id);
  const body = { metadata: { name: label.trim() }, spec: doc.spec ?? {} };

  async function start(other: string) {
    setFrom(other);
    setUnread(undefined);
    if (!other) return setText(exampleVersion);
    try {
      const all = await apiFetch<TemplateVersion[] | null>("GET", versionsApi(other));
      const v = all?.find((x) => x.latest) ?? all?.at(-1);
      setText(v ? versionText(v) : exampleVersion);
    } catch (err) {
      if (isShown(err)) setUnread(err);
    }
  }

  return (
    <DialogForm
      title={`Publish a version of ${templateTitle(template)}`}
      submit="Publish version"
      busyLabel="Publishing…"
      busy={w.busy}
      failure={w.failure && <Failure error={w.failure} what="Nothing was published." />}
      request={{ method: "POST", path, body }}
      onSubmit={() => {
        setTouched(true);
        const l = label.trim();
        if (!doc.spec || !versionLabel.test(l) || versions.some((v) => v.spec.version === l)) return;
        void w.run("POST", path, body, () => {
          say(`Version ${l} published`);
          onDone();
        });
      }}
      onCancel={onCancel}
    >
      <TextField id="version-label" label="Version" mono value={label} onChange={(e) => setLabel(e.target.value)} {...(labelError ? { error: labelError } : {})} required />
      <SelectField
        id="version-from"
        label="Start from"
        value={from}
        onChange={(e) => void start(e.target.value)}
        options={[{ value: "", label: "An example" }, ...(latest ? [{ value: id, label: `This template's ${latest.spec.version}` }] : []), ...(templates.data ?? []).filter((t) => t.metadata.id !== id).map((t) => ({ value: t.metadata.id, label: templateTitle(t) }))]}
      />
      {unread && <RequestError error={unread} what="that template's versions" />}
      <TextAreaField id="version-document" label="Parameters and apps, as JSON" rows={14} value={text} onChange={(e) => setText(e.target.value)} {...(touched && doc.problem ? { error: doc.problem } : {})} />
      <p className="field-hint">A published version can't be changed. Never write a secret's value in it.</p>
    </DialogForm>
  );
}
