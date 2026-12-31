// Bundles the Workflow code once, at build time: `npm run build` runs this
// after tsc. The Workers load the files with `workflowBundle: { codePath }`.
import { writeFile } from 'node:fs/promises';
import { bundleWorkflowCode } from '@temporalio/worker';
import { BUNDLE_MODULES, type BundleName, bundlePath } from './bundles';

async function main() {
  for (const name of Object.keys(BUNDLE_MODULES) as BundleName[]) {
    const { code } = await bundleWorkflowCode({ workflowsPath: require.resolve(`./${BUNDLE_MODULES[name]}`) });
    await writeFile(bundlePath(name), code);
    console.log(`Wrote ${bundlePath(name)}`);
  }
}

main().catch((err) => {
  console.error('Bundling the Workflow code failed:', err);
  process.exit(1);
});
