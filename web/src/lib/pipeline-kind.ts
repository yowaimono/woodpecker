import type { Pipeline } from '~/lib/api/types';

export type PipelineKind = 'ci' | 'cd' | 'unknown';
export type PipelineKindReason =
  | 'deployment'
  | 'configuration'
  | 'workflow'
  | 'step'
  | 'release'
  | 'production_tag'
  | 'pull_request'
  | 'push'
  | 'unknown';

export type PipelineKindSource = Pick<Pipeline, 'event'> &
  Partial<Pick<Pipeline, 'ref' | 'deploy_to' | 'workflows' | 'kind_hints'>>;

export interface PipelineKindClassification {
  kind: PipelineKind;
  reason: PipelineKindReason;
}

// Match complete tokens, including camelCase, rather than substrings such as
// "develop", "build-cdn" or "codec". A test about deployment is still CI.
function isDeliveryName(name: string, workflow = false): boolean {
  const words = name
    .replace(/([a-z\d])([A-Z])/g, '$1 $2')
    .toLowerCase()
    .split(/[^a-z\d]+/)
    .filter(Boolean);
  if (/部署|发版|發版/.test(name)) {
    return !/测试|測試|检查|檢查|校验|校驗/.test(name.replace(/测试环境|測試環境/g, ''));
  }
  const delivery = words.findIndex((word) =>
    ['cd', 'deploy', 'deployment', 'delivery', 'publish', 'rollout', 'activate', 'activation'].includes(word),
  );
  if (delivery !== -1) {
    const checks = ['lint', 'check', 'checks', 'verify', 'validate', 'validation', 'spec', 'specs'];
    if (words.some((word) => checks.includes(word)) && !words.includes('and')) return false;
    // "test deployment" and "deploy test frontend" target a test environment;
    // "deployment tests" / "test-deploy-script" describe validation instead.
    if (words.some((word) => ['tests', 'testing', 'spec', 'specs'].includes(word))) return false;
    if (words.at(-1) === 'test' || (words[0] === 'test' && words.at(-1) === 'script')) return false;
    return true;
  }
  // Bare environment names only describe delivery when used as workflow names.
  return workflow && /^(?:production|staging|release)(?:[._-]ya?ml)?$/i.test(name);
}

/** Actual workflow/step evidence takes precedence over event-based fallbacks. */
export function classifyPipelineKind(pipeline: PipelineKindSource): PipelineKindClassification {
  // Detail/SSE trees are authoritative when present; compact list hints must
  // never override updated or skipped steps in a live pipeline.
  const workflows = pipeline.workflows?.filter((workflow) => workflow.state !== 'skipped');
  const kinds = workflows?.map((workflow) => workflow.kind) ?? pipeline.kind_hints?.kinds ?? [];
  if (kinds.includes('cd')) {
    return { kind: 'cd', reason: 'configuration' };
  }
  const inferredWorkflows = workflows?.filter((workflow) => workflow.kind !== 'ci');
  const workflowNames = inferredWorkflows?.map((workflow) => workflow.name) ?? pipeline.kind_hints?.workflows ?? [];
  const stepNames =
    inferredWorkflows?.flatMap((workflow) =>
      (workflow.children ?? [])
        .filter((step) => step.state !== 'skipped' && step.type !== 'clone' && step.type !== 'service')
        .map((step) => step.name),
    ) ??
    pipeline.kind_hints?.steps ??
    [];
  if (workflowNames.some((name) => isDeliveryName(name, true))) {
    return { kind: 'cd', reason: 'workflow' };
  }
  if (stepNames.some((name) => isDeliveryName(name))) {
    return { kind: 'cd', reason: 'step' };
  }

  if (kinds.includes('ci')) {
    return { kind: 'ci', reason: 'configuration' };
  }
  if (pipeline.event === 'deployment' || (pipeline.deploy_to?.trim() ?? '') !== '') {
    return { kind: 'cd', reason: 'deployment' };
  }

  if (pipeline.event === 'release') {
    return { kind: 'cd', reason: 'release' };
  }

  const ref = pipeline.ref?.trim() ?? '';
  const isTag = pipeline.event === 'tag' || ref.startsWith('refs/tags/');
  const tag = ref.replace(/^refs\/tags\//, '');
  if (isTag && /^prod-v\d[\w.+-]*$/i.test(tag)) {
    return { kind: 'cd', reason: 'production_tag' };
  }

  if (['pull_request', 'pull_request_closed', 'pull_request_metadata'].includes(pipeline.event)) {
    return { kind: 'ci', reason: 'pull_request' };
  }

  if (pipeline.event === 'push') {
    return { kind: 'ci', reason: 'push' };
  }

  return { kind: 'unknown', reason: 'unknown' };
}
