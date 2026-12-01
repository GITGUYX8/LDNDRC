declare module "gzweb" {
  export class SceneManager {
    constructor(options: {
      elementId: string;
      websocketUrl: string;
      enableLights?: boolean;
    });
    destroy?: () => void;
    disconnect?: () => void;
    resize?: () => void;
  }
}
