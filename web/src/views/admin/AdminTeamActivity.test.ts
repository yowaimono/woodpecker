import { flushPromises, mount } from '@vue/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createI18n } from 'vue-i18n';

import en from '~/assets/locales/en.json';

import AdminTeamActivity from './AdminTeamActivity.vue';

const getTeamActivityScope = vi.fn();
const updateTeamActivityScope = vi.fn();
const notify = vi.fn();
const notifyError = vi.fn();

vi.mock('~/compositions/useApiClient', () => ({ default: () => ({ getTeamActivityScope, updateTeamActivityScope }) }));
vi.mock('~/compositions/useNotifications', () => ({ default: () => ({ notify, notifyError }) }));

const global = { plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })] };

describe('admin team activity', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    getTeamActivityScope.mockResolvedValue({
      repositories: [
        { id: 1, full_name: 'kortran/backend', default_branch: 'main' },
        { id: 2, full_name: 'kortran/cloud_desktop_ui', default_branch: 'develop' },
      ],
      selected_repo_ids: [1],
    });
    updateTeamActivityScope.mockResolvedValue(undefined);
  });

  it('loads the global scope, supports searching, saves only the selected repositories', async () => {
    const wrapper = mount(AdminTeamActivity, { global });
    await flushPromises();
    const checkboxes = wrapper.findAll('tbody input[type="checkbox"]');
    expect(checkboxes).toHaveLength(2);
    expect((checkboxes[0].element as HTMLInputElement).checked).toBe(true);
    expect((checkboxes[1].element as HTMLInputElement).checked).toBe(false);
    expect(wrapper.find('button').element).toBeDefined();

    await wrapper.get('input[aria-label="Filter repositories…"]').setValue('desktop');
    expect(wrapper.findAll('tbody tr')).toHaveLength(1);
    await wrapper.get('tbody input[type="checkbox"]').setValue(true);
    await wrapper.get('button').trigger('click');
    await flushPromises();

    expect(updateTeamActivityScope).toHaveBeenCalledWith([1, 2]);
    expect(notify).toHaveBeenCalledWith({ title: 'Team repository scope saved', type: 'success' });
    wrapper.unmount();
  });

  it('keeps existing selections available at the eight-repository limit', async () => {
    getTeamActivityScope.mockResolvedValue({
      repositories: Array.from({ length: 9 }, (_, index) => ({
        id: index + 1,
        full_name: `team/repo-${index + 1}`,
        default_branch: 'main',
      })),
      selected_repo_ids: Array.from({ length: 8 }, (_, index) => index + 1),
    });
    const wrapper = mount(AdminTeamActivity, { global });
    await flushPromises();
    const checkboxes = wrapper.findAll('tbody input[type="checkbox"]');
    expect(checkboxes.slice(0, 8).every((checkbox) => !(checkbox.element as HTMLInputElement).disabled)).toBe(true);
    expect((checkboxes[8].element as HTMLInputElement).disabled).toBe(true);
    wrapper.unmount();
  });

  it('keeps the form available after an API load error', async () => {
    getTeamActivityScope.mockRejectedValueOnce(new Error('offline'));
    const wrapper = mount(AdminTeamActivity, { global });
    await flushPromises();
    expect(wrapper.text()).toContain('Repository scope could not be loaded');
    expect(wrapper.find('button').exists()).toBe(true);
    wrapper.unmount();
  });
});
