import { defineConfig, type Plugin } from "vite";

/**
 * Same guard as the control panel (see control-panel/web/vite.config.ts).
 *
 * When no simulation is running, `gzweb` receives an empty `worlds` reply and
 * sends `scene,,,`. gz-launch accepts it (three commas) and then indexes
 * frameParts[1] out of bounds, crashing the websocket bridge. Ignore an empty
 * world list instead of asking for a nameless world.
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

export default defineConfig({
  plugins: [gzwebEmptyWorldGuard()],
  optimizeDeps: {
    exclude: ["gzweb"],
  },
});
