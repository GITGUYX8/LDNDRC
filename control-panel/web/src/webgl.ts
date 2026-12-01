import { useEffect, useState } from "react";

export interface WebGPU {
  api: "webgl2" | "webgl" | "none";
  renderer: string;
}

/**
 * Measure what actually renders the Sim pane on this student's browser.
 * WEBGL_debug_renderer_info gives the real GPU string on Chromium; Firefox
 * and hardened browsers mask it, so we degrade to the API level only.
 */
export function useWebGL(): WebGPU {
  const [info, setInfo] = useState<WebGPU>({ api: "none", renderer: "" });
  useEffect(() => {
    try {
      const canvas = document.createElement("canvas");
      const gl =
        (canvas.getContext("webgl2") as WebGL2RenderingContext | null) ??
        (canvas.getContext("webgl") as WebGLRenderingContext | null);
      if (!gl) return;
      const ext = gl.getExtension("WEBGL_debug_renderer_info");
      const renderer = ext
        ? String(gl.getParameter(ext.UNMASKED_RENDERER_WEBGL))
        : "";
      setInfo({
        api: "webgl2" in canvas || gl.getParameter(gl.VERSION).startsWith("WebGL 2") ? "webgl2" : "webgl",
        renderer: renderer || gl.getParameter(gl.VERSION),
      });
    } catch {
      /* blocked — leave "none" */
    }
  }, []);
  return info;
}

const THEME_KEY = "ldndrc.theme";

/** Which visual theme the shell is running. One theme today; a switcher later. */
export function currentTheme(): string {
  return localStorage.getItem(THEME_KEY) ?? "Ryoku Base";
}
