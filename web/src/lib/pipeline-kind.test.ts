import { describe, expect, it } from 'vitest';

import type { PipelineWorkflow } from '~/lib/api/types';
import { StepType, WebhookEvents } from '~/lib/api/types';

import type { PipelineKindSource } from './pipeline-kind';
import { classifyPipelineKind } from './pipeline-kind';

type Source = PipelineKindSource;
const source = (overrides: Partial<Source> = {}): Source => ({
  event: WebhookEvents.Push,
  ref: 'refs/heads/main',
  deploy_to: '',
  ...overrides,
});

describe('pipeline kind hints', () => {
  it.each([WebhookEvents.PullRequest, WebhookEvents.PullRequestClosed, WebhookEvents.PullRequestMetadata])(
    'marks %s as integration activity',
    (event) => {
      expect(classifyPipelineKind(source({ event }))).toEqual({ kind: 'ci', reason: 'pull_request' });
    },
  );

  it('marks an ordinary push as CI, including a branch named after production', () => {
    expect(classifyPipelineKind(source({ ref: 'refs/heads/prod-v2026.11.02.1' }))).toEqual({
      kind: 'ci',
      reason: 'push',
    });
  });

  it('gives an explicit deployment target precedence over a push event', () => {
    expect(classifyPipelineKind(source({ deploy_to: 'production' }))).toEqual({ kind: 'cd', reason: 'deployment' });
  });

  it('does not treat a whitespace-only target as deployment evidence', () => {
    expect(classifyPipelineKind(source({ deploy_to: '  ' })).kind).toBe('ci');
  });

  it.each([WebhookEvents.Deploy, WebhookEvents.Release])('recognizes the %s delivery event', (event) => {
    expect(classifyPipelineKind(source({ event })).kind).toBe('cd');
  });

  it.each([
    'refs/tags/prod-v2026.11.02.1',
    'refs/tags/prod-v2026.11.02.1-server',
    'refs/tags/prod-v2026.11.02.1-media-worker',
    'prod-v2026.11.02.1',
  ])('recognizes our production tag convention: %s', (ref) => {
    expect(classifyPipelineKind(source({ event: WebhookEvents.Tag, ref }))).toEqual({
      kind: 'cd',
      reason: 'production_tag',
    });
  });

  it('recognizes a manual rerun that retains a production tag ref', () => {
    expect(
      classifyPipelineKind(source({ event: WebhookEvents.Manual, ref: 'refs/tags/prod-v2026.11.02.1' })).kind,
    ).toBe('cd');
  });

  it.each(['refs/tags/v1.0.0', 'refs/tags/docs-update', 'refs/tags/prod-version', 'refs/tags/not-prod-v1'])(
    'does not assume every tag is CD: %s',
    (ref) => {
      expect(classifyPipelineKind(source({ event: WebhookEvents.Tag, ref }))).toEqual({
        kind: 'unknown',
        reason: 'unknown',
      });
    },
  );

  it.each([WebhookEvents.Cron, WebhookEvents.Manual])('does not guess the purpose of a %s run', (event) => {
    expect(classifyPipelineKind(source({ event })).kind).toBe('unknown');
  });

  it('tolerates missing optional runtime metadata in historical responses', () => {
    const historical = { event: WebhookEvents.Push } as Source;
    expect(classifyPipelineKind(historical).kind).toBe('ci');
  });

  it.each(['Deploy and verify test components', 'Activate and verify test frontend'])(
    'recognizes develop CD from the real executed step: %s',
    (name) => {
      expect(
        classifyPipelineKind(source({ ref: 'refs/heads/develop', kind_hints: { workflows: ['test'], steps: [name] } })),
      ).toEqual({ kind: 'cd', reason: 'step' });
    },
  );

  it.each(['deploy', 'deploy-staging.yaml', 'develop-cd', 'production', 'release', 'deployFrontend', '测试环境部署'])(
    'recognizes delivery workflow %s regardless of trigger',
    (name) => {
      expect(classifyPipelineKind(source({ event: WebhookEvents.Manual, kind_hints: { workflows: [name] } }))).toEqual({
        kind: 'cd',
        reason: 'workflow',
      });
    },
  );

  it.each([
    'develop',
    'test',
    'build-cdn',
    'codec',
    'deployment tests',
    'test-deploy-script',
    'deploy-lint',
    '部署测试',
  ])('does not mistake CI workflow %s for delivery', (name) => {
    expect(classifyPipelineKind(source({ kind_hints: { workflows: [name], steps: ['build', 'test'] } })).kind).toBe(
      'ci',
    );
  });

  it('does not classify all develop pushes as CD', () => {
    expect(classifyPipelineKind(source({ ref: 'refs/heads/develop' }))).toEqual({ kind: 'ci', reason: 'push' });
  });

  const workflow = (overrides: Partial<PipelineWorkflow> = {}): PipelineWorkflow => ({
    id: 1,
    pipeline_id: 1,
    pid: 1,
    name: 'test',
    state: 'success',
    ...overrides,
  });

  it('uses declared kinds before name and event guesses', () => {
    expect(classifyPipelineKind(source({ kind_hints: { kinds: ['cd'] } }))).toEqual({
      kind: 'cd',
      reason: 'configuration',
    });
    expect(
      classifyPipelineKind(
        source({
          event: WebhookEvents.Tag,
          ref: 'refs/tags/prod-v2026.12.03.1',
          workflows: [workflow({ kind: 'ci', name: 'deployment tests' })],
        }),
      ),
    ).toEqual({ kind: 'ci', reason: 'configuration' });
  });

  it('keeps delivery evidence from an unannotated workflow alongside declared CI', () => {
    expect(classifyPipelineKind(source({ kind_hints: { kinds: ['ci'], steps: ['Deploy application'] } })).kind).toBe(
      'cd',
    );
  });

  it('lets each explicit CI declaration suppress that workflow name and its steps', () => {
    expect(
      classifyPipelineKind(
        source({
          workflows: [
            workflow({
              kind: 'ci',
              name: 'deploy-check',
              children: [
                {
                  id: 1,
                  uuid: '',
                  pipeline_id: 1,
                  pid: 2,
                  ppid: 1,
                  name: 'Deploy test fixture',
                  state: 'success',
                  exit_code: 0,
                },
              ],
            }),
          ],
        }),
      ),
    ).toEqual({ kind: 'ci', reason: 'configuration' });
  });

  it('ignores skipped workflows, skipped steps, services and clone steps', () => {
    expect(
      classifyPipelineKind(
        source({
          workflows: [
            workflow({ name: 'deploy', kind: 'cd', state: 'skipped' }),
            workflow({
              children: [
                {
                  id: 1,
                  uuid: '',
                  pipeline_id: 1,
                  pid: 2,
                  ppid: 1,
                  name: 'Deploy frontend',
                  state: 'skipped',
                  exit_code: 0,
                },
                {
                  id: 2,
                  uuid: '',
                  pipeline_id: 1,
                  pid: 3,
                  ppid: 1,
                  name: 'deploy',
                  state: 'success',
                  exit_code: 0,
                  type: StepType.Service,
                },
                {
                  id: 3,
                  uuid: '',
                  pipeline_id: 1,
                  pid: 4,
                  ppid: 1,
                  name: 'deploy',
                  state: 'success',
                  exit_code: 0,
                  type: StepType.Clone,
                },
              ],
            }),
          ],
          kind_hints: { steps: ['Deploy stale data'] },
        }),
      ).kind,
    ).toBe('ci');
  });

  it('classifies a failed deployment attempt as CD', () => {
    expect(classifyPipelineKind(source({ workflows: [workflow({ name: 'deploy', state: 'failure' })] })).kind).toBe(
      'cd',
    );
  });

  it('agrees between compact list hints and the detail workflow tree', () => {
    const step = {
      id: 1,
      uuid: '',
      pipeline_id: 1,
      pid: 2,
      ppid: 1,
      name: 'Activate and verify test frontend',
      state: 'success' as const,
      exit_code: 0,
    };
    expect(classifyPipelineKind(source({ workflows: [workflow({ children: [step] })] }))).toEqual(
      classifyPipelineKind(source({ kind_hints: { workflows: ['test'], steps: [step.name] } })),
    );
  });
});
