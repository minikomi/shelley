<template>
  <Modal :is-open="isOpen" title="Executable tools" class-name="modal-wide" @close="emit('close')">
    <div class="registry-toolbar">
      <span class="profiles-hint">Enable registered tools in a profile.</span>
      <Button size="small" severity="secondary" label="+ Add executable" @click="add" />
    </div>
    <p v-if="!loading && !tools.length && !loadFailed" class="profiles-hint">No executables registered.</p>
    <details v-for="(tool, index) in tools" :key="tool.id" class="registry-row" :open="tool.isNew">
      <summary><strong>{{ tool.descriptor?.name || "New executable" }}</strong>
        <span v-if="tool.isNew" class="profiles-hint">Unsaved</span>
        <small v-else>{{ tool.descriptor?.description }}</small>
      </summary>
      <div class="registry-body">
      <template v-if="tool.isNew">
        <label :for="`exec-path-${tool.id}`">Path on the Shelley host</label>
        <div class="registry-path-picker">
          <input :id="`exec-path-${tool.id}`" v-model="tool.path" class="profiles-name" placeholder="Paste a path or browse…" spellcheck="false" @input="invalidate(tool)" />
          <Button size="small" severity="secondary" label="Browse…" @click="picker = tool" />
        </div>
        <Button size="small" label="Run --describe" :loading="tool.discovering"
          :disabled="!tool.path.trim() || tool.discovering" @click="describe(tool)" />
        <small class="profiles-hint">Runs the program. Only use a path you trust.</small>

      </template>
      <template v-else>
        <code class="registry-path">{{ tool.path }}</code>
        <Button size="small" severity="secondary" label="Refresh" :loading="tool.discovering"
          :disabled="tool.discovering || busy" @click="refresh(tool)" />
        <small v-if="tool.refreshed" role="status">Refreshed</small>
      </template>
      <p v-if="tool.describeError" class="profiles-error" role="alert">{{ tool.describeError }}</p>
      <template v-if="tool.descriptor">
        <p v-if="tool.isNew">{{ tool.descriptor.description }}</p>
        <div class="registry-schema">
          <small class="profiles-hint">Input schema</small>
          <HighlightedCode tag="pre" language="json" :source="JSON.stringify(tool.descriptor.input_schema, null, 2)" />
        </div>
      </template>
      <Button text size="small" :severity="tool.isNew ? 'secondary' : 'danger'" :label="tool.isNew ? 'Discard draft' : 'Remove tool'" @click="tools.splice(index, 1)" />
      </div>
    </details>
    <p v-if="error" class="profiles-error" role="alert">{{ error }}</p>
    <template #footer>
      <Button severity="secondary" label="Cancel" @click="emit('close')" />
      <Button label="Save" :loading="busy"
        :disabled="loading || loadFailed || tools.some((tool) => tool.discovering || (tool.isNew && !tool.receipt))"
        @click="save" />
    </template>
  </Modal>
  <FileFinderModal v-if="picker" :is-open="true" title="Choose a host executable"
    :initial-dir="picker.path.startsWith('/') ? picker.path.slice(0, picker.path.lastIndexOf('/')) || '/' : '/opt/shelley-tools'"
    @select="pickPath" @close="picker = null" />
</template>
<script setup lang="ts">
import { ref, watch } from "vue";
import Button from "primevue/button";
import Modal from "./Modal.vue";
import HighlightedCode from "./HighlightedCode.vue";
import FileFinderModal from "./FileFinderModal.vue";
import { executableToolsApi } from "../../services/api";
import type { ExecutableTool } from "../../types";

const props = defineProps<{ isOpen: boolean }>();
const emit = defineEmits<{ (e: "close"): void }>();
type Descriptor = Pick<ExecutableTool, "name" | "description" | "input_schema">;
type Draft = {
  id: number;
  path: string;
  descriptor: Descriptor | null;
  receipt: string;
  isNew: boolean;
  discovering: boolean;
  describeError: string;
  refreshed?: boolean;
};
const tools = ref<Draft[]>([]);
const picker = ref<Draft | null>(null);
function pickPath(path: string) {
  if (!picker.value) return;
  picker.value.path = path;
  invalidate(picker.value);
  picker.value = null;
}
const error = ref("");
const busy = ref(false);
const loading = ref(false);
const loadFailed = ref(false);
let nextId = 0;
watch(() => props.isOpen, async (open) => {
  if (!open) return;
  error.value = "";
  loading.value = true;
  loadFailed.value = false;
  try {
    tools.value = (await executableToolsApi.list()).map((tool) => ({
      id: nextId++, path: tool.path, descriptor: tool, receipt: "", isNew: false,
      discovering: false, describeError: "",
    }));
  } catch (err) {
    error.value = String(err);
    loadFailed.value = true;
  } finally {
    loading.value = false;
  }
});
function add() {
  tools.value.push({ id: nextId++, path: "", descriptor: null, receipt: "", isNew: true, discovering: false, describeError: "" });
}
function invalidate(tool: Draft) {
  tool.receipt = "";
  tool.descriptor = null;
  tool.describeError = "";
}
async function refresh(tool: Draft) {
  if (!tool.descriptor || tool.discovering) return;
  tool.discovering = true;
  tool.refreshed = false;
  tool.describeError = "";
  try {
    tool.descriptor = await executableToolsApi.refresh(tool.descriptor.name);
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
    if (tool.path === path) tool.describeError = String(err);
  } finally {
    tool.discovering = false;
  }
}
async function save() {
  error.value = "";
  busy.value = true;
  try {
    await executableToolsApi.save({
      keep: tools.value.filter((tool) => !tool.isNew).map((tool) => tool.descriptor!.name),
      receipts: tools.value.filter((tool) => tool.isNew).map((tool) => tool.receipt),
    });
    emit("close");
  } catch (err) {
    error.value = String(err);
  } finally {
    busy.value = false;
  }
}
</script>
<style scoped>
.registry-toolbar { display:flex; align-items:center; justify-content:space-between; flex-wrap:wrap; gap:.5rem; margin-bottom:1rem; }
.registry-row { border-top:1px solid var(--border); min-width:0; }
.registry-row summary { cursor:pointer; padding:.65rem .15rem; overflow-wrap:anywhere; }
.registry-row summary small { display:block; padding-inline-start:1rem; margin-top:.2rem; color:var(--text-secondary); }
.registry-row summary strong { font-family:var(--font-mono); margin-inline-end:.4rem; }
.registry-body { display:grid; min-width:0; gap:.55rem; padding:0 .25rem .7rem 1rem; }
.registry-body button { justify-self:start; }
.registry-body input { width:100%; min-width:0; }
.registry-path { overflow-wrap:anywhere; }
.registry-path-picker { display:grid; grid-template-columns:minmax(0,1fr) auto; align-items:center; gap:.5rem; }

.registry-schema pre { padding:.7rem; background:var(--bg-tertiary); overflow:auto; max-height:17rem; border-radius:.4rem; }
</style>
