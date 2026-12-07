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
      <div class="schema-modes" role="group" :aria-label="`Schema editor for ${tool.name || 'executable tool'}`">
        <Button size="small" :severity="tool.mode === 'fields' ? 'primary' : 'secondary'" label="Fields"
          :disabled="tool.mode === 'json' && !parseFields(tool.schema)"
          @click="useFields(tool)" />
        <Button size="small" :severity="tool.mode === 'json' ? 'primary' : 'secondary'" label="Edit JSON Schema"
          :disabled="tool.mode === 'fields' && !!fieldsProblem(tool)"
          @click="useJson(tool)" />
      </div>
      <template v-if="tool.mode === 'fields'">
        <p class="profiles-hint">Define flat inputs for this tool.</p>
        <div v-for="(field, fieldIndex) in tool.fields" :key="field.id" class="schema-field">
          <label :for="`field-name-${field.id}`">Input name</label>
          <input :id="`field-name-${field.id}`" v-model="field.name" class="profiles-name" />
          <label :for="`field-type-${field.id}`">Type</label>
          <select :id="`field-type-${field.id}`" v-model="field.type">
            <option value="string">Text</option>
            <option value="number">Number</option>
            <option value="integer">Integer</option>
            <option value="boolean">Boolean</option>
          </select>
          <label><input v-model="field.required" type="checkbox" /> Required</label>
          <Button size="small" severity="secondary" label="Remove input" @click="tool.fields.splice(fieldIndex, 1)" />
        </div>
        <Button size="small" severity="secondary" label="Add input" @click="addField(tool)" />
        <p v-if="fieldsProblem(tool)" class="profiles-error" role="alert">{{ fieldsProblem(tool) }}</p>
      </template>
      <template v-else>
      <label :for="`exec-schema-${tool.id}`">JSON schema</label>
      <textarea
        :id="`exec-schema-${tool.id}`"
        v-model="tool.schema"
        class="profiles-voice"
        rows="5"
        spellcheck="false"
      />
      <p v-if="!parseFields(tool.schema)" class="profiles-hint">
        Fields is unavailable: this schema is invalid or contains constraints, metadata, or nested
        structures that the fields editor cannot preserve. Edit it as JSON.
      </p>
      </template>
      <label :for="`exec-path-${tool.id}`">Absolute executable path</label>
      <input :id="`exec-path-${tool.id}`" v-model="tool.path" class="profiles-name" />
      <span>Fixed arguments</span>
      <div v-for="(_, argIndex) in tool.args" :key="argIndex" class="argument-row">
        <label :for="`exec-arg-${tool.id}-${argIndex}`">Argument {{ argIndex + 1 }}</label>
        <input :id="`exec-arg-${tool.id}-${argIndex}`" v-model="tool.args[argIndex]" class="profiles-name" />
        <Button size="small" severity="secondary" label="Remove argument" @click="tool.args.splice(argIndex, 1)" />
      </div>
      <Button size="small" severity="secondary" label="Add argument" @click="tool.args.push('')" />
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
  args: string[];
  mode: "fields" | "json";
  fields: Field[];
};
type FieldType = "string" | "number" | "integer" | "boolean";
type Field = { id: number; name: string; type: FieldType; required: boolean };
const tools = ref<Draft[]>([]);
const error = ref("");
const busy = ref(false);
const loading = ref(false);
const loadFailed = ref(false);
let nextId = 0;
let nextFieldId = 0;

// Only accept schemas which the fields editor can reconstruct without discarding
// any schema keyword. Keep the original root object to preserve whether
// additionalProperties and required were explicitly specified.
function parseFields(text: string): Field[] | null {
  try {
    const schema: unknown = JSON.parse(text);
    if (!schema || typeof schema !== "object" || Array.isArray(schema)) return null;
    const root = schema as Record<string, unknown>;
    if (Object.keys(root).some((key) => !["type", "properties", "required", "additionalProperties"].includes(key))) return null;
    if (root.type !== "object" || !root.properties || typeof root.properties !== "object" || Array.isArray(root.properties)) return null;
    if ("additionalProperties" in root && typeof root.additionalProperties !== "boolean") return null;
    const properties = root.properties as Record<string, unknown>;
    const required = root.required === undefined ? [] : root.required;
    if (!Array.isArray(required) || !required.every((name) => typeof name === "string" && Object.prototype.hasOwnProperty.call(properties, name)) || new Set(required).size !== required.length) return null;
    const fields: Field[] = [];
    for (const [name, value] of Object.entries(properties)) {
      if (!name || !value || typeof value !== "object" || Array.isArray(value)) return null;
      const property = value as Record<string, unknown>;
      if (Object.keys(property).length !== 1 || !["string", "number", "integer", "boolean"].includes(property.type as string)) return null;
      fields.push({ id: fields.length, name, type: property.type as FieldType, required: required.includes(name) });
    }
    return fields;
  } catch {
    return null;
  }
}
function fieldsProblem(tool: Draft): string {
  const names = tool.fields.map((field) => field.name);
  if (names.some((name) => !name.trim())) return "Each input needs a name.";
  if (new Set(names).size !== names.length) return "Input names must be unique.";
  return "";
}
function schemaFromFields(tool: Draft): Record<string, unknown> {
  const root = JSON.parse(tool.schema) as Record<string, unknown>;
  root.properties = Object.fromEntries(tool.fields.map((field) => [field.name, { type: field.type }]));
  const required = tool.fields.filter((field) => field.required).map((field) => field.name);
  if (required.length || "required" in root) root.required = required;
  return root;
}
function useFields(tool: Draft) {
  const fields = parseFields(tool.schema);
  if (!fields) return;
  tool.fields = fields.map((field) => ({ ...field, id: nextFieldId++ }));
  tool.mode = "fields";
}
function useJson(tool: Draft) {
  if (fieldsProblem(tool)) return;
  tool.schema = JSON.stringify(schemaFromFields(tool), null, 2);
  tool.mode = "json";
}
function addField(tool: Draft) {
  tool.fields.push({ id: nextFieldId++, name: "", type: "string", required: false });
}
const problem = computed(() => {
  for (const [index, tool] of tools.value.entries()) {
    if (tool.mode === "fields") {
      const issue = fieldsProblem(tool);
      if (issue) return `Executable tool ${index + 1}: ${issue}`;
      continue;
    }
    try {
      const schema = JSON.parse(tool.schema);
      if (!schema || typeof schema !== "object" || Array.isArray(schema)) throw new Error();
    } catch {
      return `Executable tool ${index + 1}: JSON schema must be an object.`;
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
      tools.value = (await executableToolsApi.list()).map((tool) => {
        const schema = JSON.stringify(tool.input_schema, null, 2);
        const fields = parseFields(schema);
        return {
          id: nextId++,
          name: tool.name,
          description: tool.description,
          schema,
          path: tool.path,
          args: [...(tool.args ?? [])],
          mode: fields ? "fields" as const : "json" as const,
          fields: fields?.map((field) => ({ ...field, id: nextFieldId++ })) ?? [],
        };
      });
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
    args: [],
    mode: "fields",
    fields: [],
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
        input_schema: tool.mode === "fields" ? schemaFromFields(tool) : JSON.parse(tool.schema),
        path: tool.path,
        args: tool.args,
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
.schema-modes, .argument-row, .schema-field {
  display: flex;
  gap: 0.5rem;
  align-items: center;
  flex-wrap: wrap;
}
.schema-field, .argument-row {
  padding: 0.5rem;
  border: 1px solid var(--border);
  border-radius: 0.25rem;
}
.schema-field input.profiles-name, .argument-row input {
  width: auto;
  min-width: 8rem;
  flex: 1;
}
</style>
