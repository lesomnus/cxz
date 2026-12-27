import type { Server } from "@lesomnus/payday/sandbox";
import worker from "./sandbox-worker.ts?worker&url";

// Which server the sandbox starts. The page adds the seed and the pace to the
// worker's URL each time it starts one.
export const server: Server = {
  name: "cxz",
  worker,
  url: "/app.wasm",
  wasmExec: "/wasm_exec.js",
};
