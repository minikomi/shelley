<template>
  <Modal :is-open="isOpen" title="Executable tools" class-name="modal-wide" @close="emit('close')">
    <p class="profiles-hint">
      Register trusted executables here. Registration does not grant access; enable each tool in a
      profile. Removing a tool revokes its grants.
    </p>
    <fieldset v-for="(tool, index) in tools" :key="tool.id" class="executable-editor">
      <legend>Executable tool {{ index + 1 }}</legend>
      <label :for="`exec-name-${tool.id}`">Name</label>
      <input :id="`exec-name-${tool.id}`" v-model="tool.name" class="profiles-name" />
      <label :for="`exec-description-${tool.id}`">Description</label>
      <textarea
        :id="`exec-description-${tool.id}`"
        v-model="tool.description"
        class="profiles-voice"
        rows="2"
      />
      <label :for="`exec-schema-${tool.id}`">JSON schema</label>
      <textarea
        :id="`exec-schema-${tool.id}`"
        v-model="tool.schema"
        class="profiles-voice"
        rows="5"
        spellcheck="false"
      />
      <label :for="`exec-path-${tool.id}`">Absolute executable path</label>
      <input :id="`exec-path-${tool.id}`" v-model="tool.path" class="profiles-name" />
      <label :for="`exec-args-${tool.id}`">Fixed arguments (JSON string array)</label>
      <textarea
        :id="`exec-args-${tool.id}`"
        v-model="tool.args"
        class="profiles-voice"
        rows="2"
        spellcheck="false"
      />
      <Button size="small" severity="secondary" label="Remove" @click="tools.splice(index, 1)" />
    </fieldset>
    <Button size="small" severity="secondary" label="Add executable" @click="add" />
    <p v-if="problem || error" class="profiles-error" role="alert">{{ problem || error }}</p>
    <template #footer>
      <Button severity="secondary" label="Cancel" @click="emit('close')" />
      <Button
        label="Save"
        :loading="busy"
        :disabled="!!problem || loading || loadFailed"
        @click="save"
      />
    </template>
  </Modal>
</template>
<script setup lang="ts">
import { computed, ref, watch } from "vue";
import Button from "primevue/button";
import Modal from "./Modal.vue";
import { executableToolsApi } from "../../services/api";

const props = defineProps<{ isOpen: boolean }>();
const emit = defineEmits<{ (e: "close"): void }>();
type Draft = {
  id: number;
  name: string;
  description: string;
  schema: string;
  path: string;
  args: string;
};
const tools = ref<Draft[]>([]);
const error = ref("");
const busy = ref(false);
const loading = ref(false);
const loadFailed = ref(false);
let nextId = 0;
const problem = computed(() => {
  for (const [index, tool] of tools.value.entries()) {
    try {
      const schema = JSON.parse(tool.schema);
      if (!schema || typeof schema !== "object" || Array.isArray(schema)) throw new Error();
    } catch {
      return `Executable tool ${index + 1}: JSON schema must be an object.`;
    }
    try {
      const args = JSON.parse(tool.args);
      if (!Array.isArray(args) || !args.every((arg) => typeof arg === "string")) throw new Error();
    } catch {
      return `Executable tool ${index + 1}: fixed arguments must be a JSON string array.`;
    }
  }
  return "";
});
watch(
  () => props.isOpen,
  async (open) => {
    if (!open) return;
    error.value = "";
    loading.value = true;
    loadFailed.value = false;
    try {
      tools.value = (await executableToolsApi.list()).map((tool) => ({
        id: nextId++,
        name: tool.name,
        description: tool.description,
        schema: JSON.stringify(tool.input_schema, null, 2),
        path: tool.path,
        args: JSON.stringify(tool.args ?? [], null, 2),
      }));
    } catch (err) {
      error.value = String(err);
      loadFailed.value = true;
    } finally {
      loading.value = false;
    }
  },
);
function add() {
  tools.value.push({
    id: nextId++,
    name: "",
    description: "",
    schema: '{"type":"object","properties":{}}',
    path: "",
    args: "[]",
  });
}
async function save() {
  error.value = "";
  busy.value = true;
  try {
    await executableToolsApi.save(
      tools.value.map((tool) => ({
        name: tool.name,
        description: tool.description,
        input_schema: JSON.parse(tool.schema),
        path: tool.path,
        args: JSON.parse(tool.args),
      })),
    );
    emit("close");
  } catch (err) {
    error.value = String(err);
  } finally {
    busy.value = false;
  }
}
</script>
<style scoped>
.executable-editor {
  display: grid;
  gap: 0.4rem;
  min-width: 0;
  margin: 0.75rem 0;
  padding: 0.75rem;
  border: 1px solid var(--border);
  border-radius: 0.25rem;
}
.executable-editor button {
  justify-self: start;
}
</style>
