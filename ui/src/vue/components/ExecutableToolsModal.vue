<template>
  <Modal :is-open="isOpen" title="Executable tools" class-name="modal-xwide" @close="emit('close')">
    <template #title-right><div class="models-header-actions">
      <Button size="small" label="+ Add executable" :disabled="loading || loadFailed || busy" @click="picking = true" />
    </div></template>
    <div class="models-modal" :class="{ 'models-modal-list': tools.length }">
    <div v-if="!loading && !tools.length && !loadFailed" class="models-empty">
      <p>{{ registered.length ? "All tools marked for removal." : "No executable tools." }}</p>
      <p class="models-empty-hint">{{ registered.length ? "Save to remove them, or cancel to keep them." : "Add a trusted program, then enable it in a profile." }}</p>
    </div>
    <DataTable v-if="tools.length" :value="tools" data-key="id" size="small" scrollable scroll-height="flex" :dt="modelsTableDt" class="models-datatable exec-list">
      <Column header="Name"><template #body="{ data }"><span class="models-cell-name">{{ data.descriptor?.name || 'New executable' }}</span>

      </template></Column>
      <Column header="Path"><template #body="{ data }"><code class="wrap-cell">{{ data.path }}</code></template></Column>
      <Column header="Used by"><template #body="{ data }"><span :title="usage[data.saved.name]?.join(', ')">{{ usage[data.saved.name]?.length || 0 }} {{ usage[data.saved.name]?.length === 1 ? 'profile' : 'profiles' }}</span></template></Column>
      <Column header="Description"><template #body="{ data }"><div class="wrap-cell">{{ data.descriptor?.description }}</div></template></Column>
      <Column class="models-col-actions" frozen align-frozen="right"><template #header><span class="sr-only">Actions</span></template><template #body="{ data }"><div class="models-cell-actions">
        <template v-if="deleting === data.id"><Button size="small" severity="danger" label="Delete" @click="remove(data)" /><Button size="small" text label="Cancel" @click="deleting = null" /></template>
        <template v-else><Button size="small" text label="Details" @click="detail = { ...data }" /><Button class="btn-icon btn-danger" text severity="danger" :aria-label="`Delete ${data.descriptor?.name || 'draft'}`" @click="deleting = data.id"><i class="pi pi-trash" /></Button></template>
      </div></template></Column>
    </DataTable>
    <p v-if="error" class="profiles-error" role="alert">{{ error }}</p>
    </div>
  </Modal>
  <Modal :is-open="!!detail" :title="detail?.descriptor?.name || 'Add executable'" class-name="modal-wide" @close="closeDetail">
    <template #title-right><Button v-if="detail?.saved" size="small" severity="secondary" label="Refresh" :loading="detail.discovering" :disabled="busy || detail.discovering" @click="refresh(detail)" /></template>
    <template v-if="detail"><code class="registry-path">{{ detail.path }}</code>
      <p v-if="detail.discovering" role="status">Reading tool details…</p>
      <p v-if="detail.describeError || error" class="models-error" role="alert">{{ detail.describeError || error }}</p>
      <p v-if="detail.refreshed && !detail.receipt">Up to date.</p>
      <template v-if="detail.descriptor">
        <p v-if="detail.receipt && detail.saved && detail.saved.description !== detail.descriptor.description">Current: {{ detail.saved.description }}</p>
        <p>{{ detail.descriptor.description }}</p>
        <div v-if="detail.receipt && detail.saved && schemaText(detail.saved) !== schemaText(detail.descriptor)"><small>Current input schema</small><HighlightedCode class="schema-code" tag="pre" language="json" :source="schemaText(detail.saved)" /></div>
        <small>{{ detail.receipt && detail.saved ? 'Proposed input schema' : 'Input schema' }}</small><HighlightedCode class="schema-code" tag="pre" language="json" :source="schemaText(detail.descriptor)" />
      </template>
    </template>
    <template #footer><Button text severity="secondary" :label="detail?.isNew || detail?.receipt ? 'Cancel' : 'Close'" @click="closeDetail" /><Button v-if="detail?.receipt" label="Save" :loading="busy" @click="persist()" /></template>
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
import Modal from "./Modal.vue";
import HighlightedCode from "./HighlightedCode.vue";
import DirectoryPickerModal from "./DirectoryPickerModal.vue";
import { ApiError, executableToolsApi, profilesApi } from "../../services/api";
import type { ExecutableTool } from "../../types";

const props = defineProps<{ isOpen: boolean }>();
const emit = defineEmits<{ (e: "close"): void }>();
type Descriptor = Pick<ExecutableTool, "name" | "description" | "input_schema">;
type Draft = {
  id: number;
  path: string;
  descriptor: Descriptor | null;
  saved?: Descriptor;
  receipt: string;
  isNew: boolean;
  discovering: boolean;
  describeError: string;
  refreshed?: boolean;
};
const tools = ref<Draft[]>([]);
const registered = ref<ExecutableTool[]>([]);
const usage = ref<Record<string, string[]>>(Object.create(null));
const revision = ref("");
const picking = ref(false);
const lastDirectory = ref<string>();
function pickPath(path: string) {
  picking.value = false;
  lastDirectory.value = path.slice(0, path.lastIndexOf("/")) || "/";
  const current = tools.value.find(row => row.path === path);
  if (current) { reviewRefresh(current); return; }
  const draft = ref<Draft>({ id: nextId++, path, descriptor: null, receipt: "", isNew: true, discovering: false, describeError: "" });
  detail.value = draft.value;
  void describe(draft.value);
}
const detail = ref<Draft | null>(null);
const deleting = ref<number | null>(null);
function reviewRefresh(row: Draft) { detail.value = { ...row }; void refresh(detail.value); }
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
    registered.value = snapshot.tools;
    revision.value = snapshot.revision;
    tools.value = registered.value.map((tool) => ({
      id: nextId++, path: tool.path, descriptor: tool, saved: tool, receipt: "", isNew: false,
      discovering: false, describeError: "",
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
  tool.describeError = "";
}
function schemaText(d: Descriptor) { return JSON.stringify(d.input_schema, null, 2); }
async function refresh(tool: Draft) {
  if (!tool.saved || tool.discovering) return;
  tool.discovering = true;
  tool.refreshed = false;
  tool.describeError = "";
  try {
    const result = await executableToolsApi.refresh(tool.saved.name);
    tool.descriptor = result;
    tool.receipt = result.description !== tool.saved.description || schemaText(result) !== schemaText(tool.saved) ? result.receipt : "";
    tool.refreshed = true;
  } catch (err) {
    tool.describeError = String(err);
  } finally {
    tool.discovering = false;
  }
}
async function describe(tool: Draft) {
  const path = tool.path;
  invalidate(tool);
  tool.discovering = true;
  try {
    const result = await executableToolsApi.describe(path);
    if (tool.path !== path) return;
    tool.descriptor = result;
    tool.receipt = result.receipt;
  } catch (err) {
    if (tool.path === path) tool.describeError = err instanceof Error ? err.message : String(err);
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
.registry-path { overflow-wrap:anywhere; }
.schema-code { padding:.7rem; background:var(--bg-tertiary); overflow:auto; max-height:17rem; border-radius:.4rem; }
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
