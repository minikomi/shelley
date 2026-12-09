<template>
  <Modal :is-open="isOpen" title="Executable tools" class-name="modal-xwide" @close="emit('close')">
    <template #title-right><div class="models-header-actions">
      <Button size="small" label="+ Add executable" :disabled="loading || loadFailed || busy || !canManage" @click="picking = true" />
    </div></template>
    <div class="models-modal" :class="{ 'models-modal-list': tools.length }">
    <div v-if="!loading && !tools.length && !loadFailed" class="models-empty">
      <p>{{ canManage ? "No executable tools." : "Executable tool management is unavailable." }}</p>
      <p class="models-empty-hint">{{ canManage ? "Add a trusted host program, then enable it in a profile." : "The host operator must enable this feature and authorize your account." }}</p>
    </div>
    <DataTable v-if="tools.length" :value="tools" data-key="id" size="small" scrollable scroll-height="flex" :dt="modelsTableDt" class="models-datatable exec-list">
      <Column header="Name"><template #body="{ data }"><span class="models-cell-name">{{ data.descriptor?.name || 'New executable' }}</span>

      </template></Column>
      <Column header="Path"><template #body="{ data }"><code class="wrap-cell">{{ data.path }}</code></template></Column>
      <Column header="Used by">
        <template #body="{ data }">
          <button type="button" class="text-link profiles-link" :title="usage[data.saved.name]?.join(', ') || 'Open profiles'" @click="emit('open-profiles')">
            {{ usage[data.saved.name]?.length || 0 }} {{ usage[data.saved.name]?.length === 1 ? 'profile' : 'profiles' }}
          </button>
        </template>
      </Column>
      <Column header="Hint"><template #body="{ data }"><div class="wrap-cell">{{ unavailable[data.saved.name] || data.descriptor?.hint }}</div></template></Column>
      <Column class="models-col-actions" frozen align-frozen="right"><template #header><span class="sr-only">Actions</span></template><template #body="{ data }"><div class="models-cell-actions">
        <template v-if="deleting === data.id"><Button size="small" severity="danger" label="Delete" @click="remove(data)" /><Button size="small" text label="Cancel" @click="deleting = null" /></template>
        <template v-else><Button size="small" text label="Details" @click="detail = { ...data }" /><Button class="btn-icon btn-danger" text severity="danger" :aria-label="`Delete ${data.descriptor?.name || 'draft'}`" @click="deleting = data.id"><i class="pi pi-trash" /></Button></template>
      </div></template></Column>
    </DataTable>
    <p v-if="error" class="profiles-error" role="alert">{{ error }}</p>
    </div>
  </Modal>
  <Modal :is-open="!!detail" :title="detail?.isNew ? 'Add executable' : detail?.saved?.name || 'Executable'" class-name="modal-wide executable-review" @close="closeDetail">
    <template #title-right><Button v-if="detail?.saved && !unavailable[detail.saved.name]" size="small" severity="secondary" label="Refresh" :loading="detail.discovering" :disabled="busy || detail.discovering" @click="refresh(detail)" /></template>
    <div v-if="detail" class="review-content">
      <code class="registry-path">{{ detail.path }}</code>
      <p v-if="detail.saved && unavailable[detail.saved.name]" role="status">{{ unavailable[detail.saved.name] }}</p>
      <p v-if="detail.discovering" role="status">Reading help…</p>
      <p v-if="detail.helpError || error" class="models-error" role="alert">{{ detail.helpError || error }}</p>
      <p v-if="detail.refreshed && !detail.receipt">Up to date.</p>
      <template v-if="detail.descriptor">
        <template v-if="detail.receipt && detail.saved && detail.saved.help !== detail.descriptor.help">
          <small>Current help</small><pre class="help-text">{{ detail.saved.help }}</pre>
        </template>
        <small>{{ detail.receipt && detail.saved ? 'Proposed help' : 'Help' }}</small><pre class="help-text">{{ detail.descriptor.help }}</pre>
      </template>
      <div v-if="detail.isNew && detail.descriptor">
        <label for="executable-hint">Hint (optional)</label>
        <InputText id="executable-hint" v-model="detail.hint" class="review-hint" :disabled="detail.discovering" @input="detail.receipt = ''" />
      </div>
    </div>
    <template #footer>
      <div class="review-actions">
        <Button text severity="secondary" :label="detail?.isNew || detail?.receipt ? 'Cancel' : 'Close'" @click="closeDetail" />
        <Button v-if="detail?.isNew && !detail.receipt && !detail.discovering" :label="detail.helpError ? 'Retry' : 'Update preview'" @click="readHelp(detail)" />
        <Button v-if="detail?.receipt && !detail.discovering" :label="detail?.isNew ? 'Add tool' : 'Save'" :loading="busy" @click="persist()" />
      </div>
    </template>
  </Modal>
  <DirectoryPickerModal v-if="picking" :is-open="true" executables-only
    :initial-path="lastDirectory" @select="pickPath" @close="picking = false" />
</template>
<script setup lang="ts">
import { ref, watch } from "vue";
import DataTable from "primevue/datatable";
import Column from "primevue/column";
import { modelsTableDt } from "./modelsTableDt";
import Button from "primevue/button";
import InputText from "primevue/inputtext";
import Modal from "./Modal.vue";
import DirectoryPickerModal from "./DirectoryPickerModal.vue";
import { ApiError, executableToolsApi, profilesApi } from "../../services/api";
import type { ExecutableTool } from "../../types";

const props = defineProps<{ isOpen: boolean }>();
const emit = defineEmits<{ close: []; "open-profiles": [] }>();
type Descriptor = ExecutableTool;
type Draft = {
  id: number;
  path: string;
  hint: string;
  descriptor: Descriptor | null;
  saved?: Descriptor;
  receipt: string;
  isNew: boolean;
  discovering: boolean;
  helpError: string;
  refreshed?: boolean;
};
const tools = ref<Draft[]>([]);

const canManage = ref(false);
const unavailable = ref<Record<string, string>>(Object.create(null));
const usage = ref<Record<string, string[]>>(Object.create(null));
const revision = ref("");
const picking = ref(false);
const lastDirectory = ref<string>();
function pickPath(path: string) {
  picking.value = false;
  lastDirectory.value = path.slice(0, path.lastIndexOf("/")) || "/";
  const current = tools.value.find(row => row.path === path);
  if (current) { detail.value = { ...current }; return; }
  detail.value = { id: nextId++, path, hint: "", descriptor: null, receipt: "", isNew: true, discovering: false, helpError: "" };
  void readHelp(detail.value);
}
const detail = ref<Draft | null>(null);
const deleting = ref<number | null>(null);
function closeDetail() { if (!busy.value) { detail.value = null; error.value = ""; } }
function remove(row: Draft) { void persist(row); }
const error = ref("");
const busy = ref(false);
const loading = ref(false);
const loadFailed = ref(false);
let nextId = 0;
watch(() => props.isOpen, async (open) => {
  if (!open) return;
  await load();
});
async function load() {
  error.value = "";
  loading.value = true;
  loadFailed.value = false;
  try {
    const [snapshot, profiles] = await Promise.all([executableToolsApi.list(), profilesApi.list()]);
    const byTool: Record<string, string[]> = Object.create(null);
    for (const profile of profiles) for (const name of profile.enabled_executable_tools ?? []) (byTool[name] ??= []).push(profile.name);
    usage.value = byTool;

    canManage.value = snapshot.can_manage;
    unavailable.value = Object.assign(Object.create(null), snapshot.unavailable);
    revision.value = snapshot.revision;
    tools.value = snapshot.tools.map((tool) => ({
      id: nextId++, path: tool.path, hint: tool.hint || "", descriptor: tool, saved: tool, receipt: "", isNew: false,
      discovering: false, helpError: "",
    }));
    const path = tools.value[0]?.path;
    if (!lastDirectory.value && path) lastDirectory.value = path.slice(0, path.lastIndexOf("/")) || "/";
  } catch (err) {
    error.value = String(err);
    loadFailed.value = true;
  } finally {
    loading.value = false;
  }
}

function invalidate(tool: Draft) {
  tool.receipt = "";
  tool.descriptor = null;
  tool.helpError = "";
}
async function refresh(tool: Draft) {
  if (!tool.saved || tool.discovering) return;
  tool.discovering = true;
  tool.refreshed = false;
  tool.receipt = "";
  tool.descriptor = tool.saved;
  tool.helpError = "";
  try {
    const result = await executableToolsApi.refresh(tool.saved.name);
    tool.descriptor = result;
    tool.receipt = result.help !== tool.saved.help || result.hint !== tool.saved.hint ? result.receipt : "";
    tool.refreshed = true;
  } catch (err) {
    tool.helpError = String(err);
  } finally {
    tool.discovering = false;
  }
}
async function readHelp(tool: Draft) {
  if (tool.discovering) return;
  invalidate(tool);
  tool.discovering = true;
  try {
    const result = await executableToolsApi.help(tool.path, tool.hint);
    tool.descriptor = result;
    tool.receipt = result.receipt;
  } catch (err) {
    tool.helpError = err instanceof Error ? err.message : String(err);
  } finally {
    tool.discovering = false;
  }
}
async function persist(removed?: Draft) {
  error.value = "";
  busy.value = true;
  try {
    const changed = detail.value?.receipt ? detail.value : null;
    await executableToolsApi.save({base_revision: revision.value, keep: tools.value.filter(t => t.id !== removed?.id && t.id !== changed?.id).map(t => t.saved!.name), receipts: changed ? [changed.receipt] : []});
    detail.value = null; deleting.value = null;
    await load();
  } catch (err) {
    if (err instanceof ApiError && err.status === 409) {
      deleting.value = null; detail.value = null;
      await load();
      if (!loadFailed.value) error.value = "The tool list changed. Nothing was saved. Review the updated list and try again.";
    } else error.value = String(err);
  } finally { busy.value = false; }
}
</script>
<style scoped>
.wrap-cell { white-space:normal; overflow-wrap:anywhere; }
.profiles-link { background:none; border:0; padding:0; font:inherit; cursor:pointer; }
.review-content { display:grid; gap:.75rem; }
.registry-path { overflow-wrap:anywhere; color:var(--text-secondary); }
.review-hint { width:100%; }
.review-actions { display:flex; justify-content:flex-end; gap:.5rem; width:100%; }
.help-text { padding:.7rem; background:var(--bg-tertiary); overflow:auto; white-space:pre-wrap; overflow-wrap:anywhere; max-height:17rem; border-radius:.4rem; }
@media (max-width: 640px) {
  .exec-list :deep(table), .exec-list :deep(tbody) { display:block; width:100%; min-width:0; }
  .exec-list :deep(thead) { position:absolute; width:1px; height:1px; overflow:hidden; clip-path:inset(50%); }
  .exec-list :deep(tbody tr) { display:grid; grid-template-columns:minmax(0,1fr) auto; grid-template-areas:"name actions" "description description" "path path" "usage usage"; gap:.25rem .5rem; padding:.5rem; border-bottom:1px solid var(--border); }
  .exec-list :deep(tbody td) { min-width:0; padding:0; border:0; align-self:center; white-space:normal; overflow-wrap:anywhere; }
  .exec-list :deep(td:nth-child(1)) { grid-area:name; }
  .exec-list :deep(td:nth-child(2)) { grid-area:path; font-size:.8rem; }
  .exec-list :deep(td:nth-child(3)) { grid-area:usage; font-size:.8rem; color:var(--text-secondary); }
  .exec-list :deep(td:nth-child(3))::before { content:"Used by "; }
  .exec-list :deep(td:nth-child(4)) { grid-area:description; }
  .exec-list :deep(td:nth-child(5)) { grid-area:actions; position:static; }
}
</style>
