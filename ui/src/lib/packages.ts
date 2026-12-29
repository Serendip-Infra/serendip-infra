import { capital } from "./volumes";

// Plain names for the platform's services and packages (spec 035): what each
// does, not the software behind it. The API's own name shows under "About".

/** By capability. One that isn't here goes by its own key. */
export const packageNames: Record<string, string> = {
  build: "Builds from source",
  observability: "Logs and metrics history",
  tracing: "Traces",
  inference: "Local AI model",
  secretfiles: "Secrets as files",
  replicatedstorage: "Replicated storage",
};

/** Packages the setup's progress names by provider alone. */
const providerNames: Record<string, string> = {
  "openchoreo-workflow-plane": "Builds from source",
  "openchoreo-observability-plane": "Logs and metrics history",
  "openchoreo-tracing": "Traces",
  llamacpp: "Local AI model",
};

export const serviceName = (key: string) => packageNames[key] ?? providerNames[key] ?? capital(key.replaceAll("-", " "));

/** What a package gives, in a line. The API's own words, which name the software, are under "About". */
const packageWords: Record<string, string> = {
  build: "Builds images from your source code, here in the cluster.",
  observability: "Keeps logs and metrics, so you can look back. Heavy on a 16 GB machine.",
  tracing: "Follows a request through your apps. Needs logs and metrics history.",
  inference: "A local model for AI investigations. Needs a GPU.",
  secretfiles: "Gives secrets to apps as files, and refreshes them when they change.",
  replicatedstorage: "Keeps a second copy of a volume on another machine.",
};
export const packageLine = (capability: string, description: string | undefined) => packageWords[capability] ?? (description ? sentence(description) : "");

/** The API's text as a sentence, without the decision record it cites. */
export function sentence(text: string): string {
  const t = capital(text.replace(/\s*\(ADR \d+\)/g, "").trim());
  return !t || /[.!?]$/.test(t) ? t : `${t}.`;
}
