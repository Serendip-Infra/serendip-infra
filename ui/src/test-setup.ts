// Every test starts like a freshly opened console: nothing shared, nothing
// lost, no Project met yet.
import { configure } from "@testing-library/react";
import { beforeEach } from "vitest";
import { setConnectionLost } from "./api/connection";
import { forgetShared } from "./api/shared";
import { forgetProjects } from "./lib/oldAddresses";

// Pages load on demand: the first to open one waits for its code, which on
// a busy machine takes longer than the usual second.
configure({ asyncUtilTimeout: 5_000 });

beforeEach(() => {
  forgetShared();
  forgetProjects();
  setConnectionLost(false);
});
