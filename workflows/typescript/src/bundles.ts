import { resolve } from 'node:path';

/**
 * The Workflow bundles the Workers load, by the module each one is built from.
 * `npm run build` writes them next to the compiled code (buildBundles.ts), so
 * a Worker starts without running the bundler.
 */
export const BUNDLE_MODULES = {
  transfer: 'workflows',
  bugV1: 'bugWorkflowV1',
  bugV2: 'bugWorkflowV2',
} as const;

export type BundleName = keyof typeof BUNDLE_MODULES;

/** Where the bundle built from name's module is, for `workflowBundle: { codePath }`. */
export function bundlePath(name: BundleName): string {
  return resolve(__dirname, `${BUNDLE_MODULES[name]}.bundle.js`);
}
