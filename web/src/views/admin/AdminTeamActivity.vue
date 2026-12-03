<template>
  <Settings
    :title="t('admin.settings.team_activity.title')"
    :description="t('admin.settings.team_activity.description')"
  >
    <template #headerActions>
      <Button
        color="blue"
        :text="t('admin.settings.team_activity.save')"
        :disabled="loading || error || saving || !dirty || selectedIds.length > maxRepositories"
        :is-loading="saving"
        @click="save"
      />
    </template>

    <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
      <p class="text-wp-text-alt-100 text-sm" role="status" aria-live="polite">
        {{ t('admin.settings.team_activity.selected', { count: selectedIds.length, limit: maxRepositories }) }}
      </p>
      <TextField
        v-model="search"
        class="w-full sm:max-w-80"
        :placeholder="t('admin.settings.team_activity.search')"
        :aria-label="t('admin.settings.team_activity.search')"
      />
    </div>

    <div v-if="loading" class="flex justify-center py-8" role="status">
      <Icon name="spinner" class="animate-spin" />
    </div>
    <div v-else-if="error" class="flex flex-col items-start gap-3 py-5" role="alert">
      <p class="text-wp-error-100">{{ t('admin.settings.team_activity.load_error') }}</p>
      <Button :text="t('team_activity.retry')" @click="load" />
    </div>
    <div v-else-if="filteredRepositories.length === 0" class="text-wp-text-alt-100 py-8 text-center">
      {{ search ? t('no_search_results') : t('admin.settings.team_activity.empty') }}
    </div>
    <div v-else class="overflow-x-auto">
      <table class="w-full border-collapse text-left text-sm">
        <thead class="text-wp-text-alt-100 border-wp-background-400 border-b">
          <tr>
            <th scope="col" class="w-12 px-2 py-2">
              <span class="sr-only">{{ t('admin.settings.team_activity.include') }}</span>
            </th>
            <th scope="col" class="px-2 py-2 font-medium">{{ t('team_activity.repository') }}</th>
            <th scope="col" class="px-2 py-2 font-medium">{{ t('admin.settings.team_activity.branch') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="repo in filteredRepositories"
            :key="repo.id"
            class="border-wp-background-300 border-b last:border-0"
          >
            <td class="px-2 py-3">
              <input
                :id="`team-repo-${repo.id}`"
                type="checkbox"
                class="accent-wp-control-info-100 h-4 w-4 cursor-pointer"
                :checked="isSelected(repo.id)"
                :disabled="!isSelected(repo.id) && selectedIds.length >= maxRepositories"
                @change="toggleRepository(repo.id)"
              />
            </td>
            <th scope="row" class="max-w-80 px-2 py-3 font-medium break-all">
              <label :for="`team-repo-${repo.id}`" class="cursor-pointer">{{ repo.full_name }}</label>
            </th>
            <td class="text-wp-text-alt-100 px-2 py-3 break-all">{{ repo.default_branch || '—' }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </Settings>
</template>

<script lang="ts" setup>
import { computed, onMounted, ref } from 'vue';
import { useI18n } from 'vue-i18n';

import Button from '~/components/atomic/Button.vue';
import Icon from '~/components/atomic/Icon.vue';
import Settings from '~/components/layout/Settings.vue';
import TextField from '~/components/form/TextField.vue';
import useApiClient from '~/compositions/useApiClient';
import useNotifications from '~/compositions/useNotifications';
import { useWPTitle } from '~/compositions/useWPTitle';
import type { TeamActivityScopeRepository } from '~/lib/api/types/teamActivity';

const { t } = useI18n();
const apiClient = useApiClient();
const notifications = useNotifications();
const maxRepositories = 8;
const repositories = ref<TeamActivityScopeRepository[]>([]);
const selectedIds = ref<number[]>([]);
const savedIds = ref<number[]>([]);
const search = ref('');
const loading = ref(true);
const error = ref(false);
const dirty = computed(
  () => JSON.stringify([...selectedIds.value].sort((a, b) => a - b)) !== JSON.stringify(savedIds.value),
);
const filteredRepositories = computed(() => {
  const query = search.value.trim().toLocaleLowerCase();
  return query
    ? repositories.value.filter((repo) => repo.full_name.toLocaleLowerCase().includes(query))
    : repositories.value;
});

async function load(): Promise<void> {
  loading.value = true;
  error.value = false;
  try {
    const scope = await apiClient.getTeamActivityScope();
    repositories.value = scope.repositories;
    savedIds.value = [...scope.selected_repo_ids].sort((a, b) => a - b);
    selectedIds.value = [...savedIds.value];
  } catch {
    error.value = true;
  } finally {
    loading.value = false;
  }
}

function isSelected(repoId: number): boolean {
  return selectedIds.value.includes(repoId);
}

function toggleRepository(repoId: number): void {
  selectedIds.value = isSelected(repoId)
    ? selectedIds.value.filter((id) => id !== repoId)
    : [...selectedIds.value, repoId].sort((a, b) => a - b);
}

const saving = ref(false);
async function save(): Promise<void> {
  if (saving.value || !dirty.value) return;
  saving.value = true;
  try {
    const ids = [...selectedIds.value].sort((a, b) => a - b);
    await apiClient.updateTeamActivityScope(ids);
    savedIds.value = ids;
    notifications.notify({ title: t('admin.settings.team_activity.saved'), type: 'success' });
  } catch (error) {
    notifications.notifyError(error as Error, t('admin.settings.team_activity.save_error'));
  } finally {
    saving.value = false;
  }
}

onMounted(load);
useWPTitle(computed(() => [t('admin.settings.team_activity.title'), t('admin.settings.settings')]));
</script>
