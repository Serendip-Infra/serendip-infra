// Creating from a template (spec 027 plan decision 12). The server renders
// the template, checks every parameter and every resource it would make,
// and answers each problem by field; this only shapes the request and sorts
// the answer onto the form. It decides nothing.
import type { Component, FieldError, JSONSchema, Template, TemplateOrigin, TemplateResult, TemplateUseRequest } from "../api/types";

/** A template's name for people: its display name, else its resource name. */
export const templateTitle = (t: Template) => t.spec.displayName || t.metadata.name;

/** A parameter that holds a Secret's ID (x-serendip-ref: Secret). */
export interface SecretParam {
  name: string;
  label: string;
  required: boolean;
  description: string | undefined;
}

const isSecretRef = (s: JSONSchema) => s["x-serendip-ref"] === "Secret";

/**
 * splitParameters separates the Secret parameters, which get a picker,
 * from the rest, which SchemaForm renders from the schema left over.
 */
export function splitParameters(schema: JSONSchema | undefined): { plain: JSONSchema | undefined; secrets: SecretParam[] } {
  if (!schema?.properties) return { plain: schema, secrets: [] };
  const required = new Set(schema.required ?? []);
  const props: Record<string, JSONSchema> = {};
  const secrets: SecretParam[] = [];
  for (const [name, s] of Object.entries(schema.properties)) {
    if (isSecretRef(s)) secrets.push({ name, label: s.title ?? name, required: required.has(name), description: s.description });
    else props[name] = s;
  }
  return { plain: { ...schema, properties: props, required: (schema.required ?? []).filter((n) => n in props) }, secrets };
}

/** The form's own choices, beside the parameters. */
export interface UseForm {
  version: string;
  project: string;
  /** "new" makes an Application named applicationName; "existing" adds to application. */
  target: "new" | "existing";
  applicationName: string;
  application: string;
  prefix: string;
  environment: string;
}

/** The request body. Empty choices are left out, so the server's defaults apply. */
export function templateRequest(form: UseForm, parameters: Record<string, unknown>): TemplateUseRequest {
  const req: TemplateUseRequest = {};
  if (form.version) req.version = form.version;
  if (Object.keys(parameters).length > 0) req.parameters = parameters;
  if (form.project) req.project = form.project;
  if (form.target === "new") {
    if (form.applicationName) req.applicationName = form.applicationName;
  } else if (form.application) req.application = form.application;
  if (form.prefix) req.prefix = form.prefix;
  if (form.environment) req.environment = form.environment;
  return req;
}

/** The capability behind each package a template's body may require (api/server.go's packages). */
export const requiredCapability: Record<string, string> = { builds: "build" };

/** The request's own fields, which a problem may name. */
const requestFields = new Set(["version", "project", "application", "applicationName", "prefix", "environment"]);

/**
 * sortErrors puts each of a problem's errors beside its field: a parameter
 * ("parameters.port"), one of the request's own fields, or, for anything
 * else (a rendered Component's field, the parameters as a whole), the list
 * under the form.
 */
export function sortErrors(errors: FieldError[]): { params: Record<string, string>; request: Record<string, string>; other: FieldError[] } {
  const params: Record<string, string> = {};
  const request: Record<string, string> = {};
  const other: FieldError[] = [];
  const add = (into: Record<string, string>, key: string, detail: string) => {
    into[key] = into[key] ? `${into[key]}; ${detail}` : detail;
  };
  for (const e of errors) {
    if (e.field.startsWith("parameters.") && e.field.length > "parameters.".length) add(params, e.field.slice("parameters.".length), e.detail);
    else if (requestFields.has(e.field)) add(request, e.field, e.detail);
    else other.push(e);
  }
  return { params, request, other };
}

const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "medium" });

/** "Created from web-server 1.0 by admin on 28 Nov 2026". */
export function provenance(o: TemplateOrigin): string {
  const at = Date.parse(o.at);
  const when = Number.isNaN(at) ? o.at : dateFormat.format(at);
  return `Created from ${o.templateName} ${o.version} by ${o.by.replace(/^person:/, "")} on ${when}`;
}

/** One line of a preview: what kind of resource, its name, and what it is. */
export interface PreviewItem {
  key: string;
  kind: string;
  name: string;
  detail: string;
}

function componentDetail(c: Component): string {
  const parts = [c.spec.source ? `built from ${c.spec.source.repository}` : c.spec.image];
  const ports = (c.spec.ports ?? []).map((p) => `${p.name} ${p.port || "from its image"}${p.expose ? " (exposed)" : ""}`);
  if (ports.length > 0) parts.push(`ports ${ports.join(", ")}`);
  const deps = (c.spec.dependencies ?? []).map((d) => `${d.env} from ${d.component.replace(/^new:Component\//, "")}`);
  if (deps.length > 0) parts.push(`uses ${deps.join(", ")}`);
  const secrets = (c.spec.secretEnv ?? []).map((s) => s.env);
  if (secrets.length > 0) parts.push(`secret variables ${secrets.join(", ")}`);
  return parts.join("; ");
}

/** The preview as a list, in the order create writes it. */
export function previewItems(r: TemplateResult, envName: (id: string) => string): PreviewItem[] {
  const items: PreviewItem[] = [];
  if (r.application) items.push({ key: r.application.metadata.id, kind: "Application", name: r.application.metadata.name, detail: "new" });
  for (const c of r.components ?? []) items.push({ key: c.metadata.id, kind: "Component", name: c.metadata.name, detail: componentDetail(c) });
  for (const d of r.deployments ?? []) {
    const env = d.metadata.ownerRefs?.find((o) => o.kind === "Environment")?.id;
    items.push({ key: d.metadata.id, kind: "Deployment", name: d.metadata.name, detail: env ? `to ${envName(env)}, latest release` : "latest release" });
  }
  return items;
}
