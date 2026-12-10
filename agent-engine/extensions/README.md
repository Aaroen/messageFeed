# Pi Extensions (Plugins) Directory

Place Pi coding-agent compatible extensions (`.ts` / `.js` files, or subdirectories with `index.ts`, `index.js`, or `package.json`) here or in the runtime host directory configured by `AGENT_PI_EXTENSIONS_DIR` (default `/data/messagefeed/pi-extensions` on `gcp-us`).

## Adding Official Pi Plugins (e.g. `subagent`)
1. Copy the extension folder (for example Pi's official `examples/extensions/subagent` directory) into `/data/messagefeed/pi-extensions/subagent/`.
2. The `agent-engine` sidecar automatically discovers all valid extension entry points on the next wake turn (when `AGENT_PI_EXTENSIONS_ENABLED=true`, which is the default) without changing application code.
3. Verify discovery via `GET http://127.0.0.1:60010/v1/capabilities` with `X-Internal-Agent-Token`.

> Security boundary: `createAgentSession` always keeps `noTools: "builtin"` so built-in `read`, `bash`, `edit`, and `write` remain disabled regardless of loaded extensions.
