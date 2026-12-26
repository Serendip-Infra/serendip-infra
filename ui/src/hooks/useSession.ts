import { apiFetch } from "../api/client";
import type { SessionInfo } from "../api/types";
import { usePoll } from "./usePoll";

/** Who is signed in, for saying "you" and for what only someone else may do. */
export const useSession = () => usePoll((s) => apiFetch<SessionInfo>("GET", "/v1/session", undefined, s), 300_000, "session");
