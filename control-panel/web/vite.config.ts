import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";

/**
 * gzweb answers an empty `worlds` response (no simulation running yet) with
 * `scene,,,` — a scene request that carries no world name. gz-launch accepts
 * that frame because it contains three commas, then indexes frameParts[1] out
 * of bounds and segfaults in the logging path, taking the websocket bridge
 * down (and with it every viewer). The bridge is restarted by supervisord, the
 * page retries, and the crash repeats.
 *
 * The control panel listens for a real world before it starts gzweb, which
 * makes that frame practically unreachable, but we still guard the library:
 * an empty world list must simply be ignored until a world exists.
 */
const EMPTY_WORLD_GUARD =
  /this\.world\s*=\s*msg\[\s*(["'])data\1\s*\]\[0\];\s*this\.sendMessage\(\s*\[\s*(["'])scene\2\s*,\s*this\.world\s*,\s*(["'])\3\s*,\s*(["'])\4\s*\]\s*\);/;

const GUARDED_WORLD_HANDLER =
  'if (!msg["data"] || msg["data"].length === 0) { break; } ' +
  'this.world = msg["data"][0]; ' +
  'this.sendMessage(["scene", this.world, "", ""]);';

function gzwebEmptyWorldGuard(): Plugin {
  return {
    name: "gzweb-empty-world-guard",
    enforce: "pre",
    transform(code, id) {
      const file = id.split("?")[0];
      if (!file.includes("/node_modules/gzweb/") || !file.endsWith("gzweb.module.js")) {
        return null;
      }
      if (!EMPTY_WORLD_GUARD.test(code)) {
        if (code.includes('["scene"') || code.includes("['scene'")) {
          this.warn(
            `gzweb guard: worlds->scene handshake not found in ${file}; ` +
              "the empty-world crash is unguarded for this gzweb build.",
          );
        }
        return null;
      }
      return { code: code.replace(EMPTY_WORLD_GUARD, GUARDED_WORLD_HANDLER), map: null };
    },
  };
}

// Student SPA is served by the Go binary itself (embed.FS on `/`).
// Keep base "/" so asset URLs work behind control.ros-platform.local.
export default defineConfig({
  plugins: [gzwebEmptyWorldGuard(), react()],
  base: "/",
  build: {
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: false,
  },
  optimizeDeps: {
    // The guard transform must see the real module in dev instead of a
    // pre-bundled copy.
    exclude: ["gzweb"],
  },
  server: {
    port: 5173,
    proxy: {
      "/api": "http://127.0.0.1:18082",
      "/healthz": "http://127.0.0.1:18082",
    },
  },
});
