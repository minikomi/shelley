<!-- Edit with Shelley: the snippet (embed/edit-with-shelley.html) that
     puts a button on the user's own pages to open Shelley beside them, and
     the sites whose pages may frame Shelley (/api/embed-origins). On
     exe.dev, its proxy decides which pages may frame Shelley. -->
<template>
  <Modal
    :is-open="isOpen"
    :title="t('editWithShelley')"
    class-name="embed-modal modal-wide"
    @close="emit('close')"
  >
    <label for="site-search"><strong>Which site do you want to edit?</strong></label>
    <InputText id="site-search" v-model="search" fluid placeholder="Find a project or port…" autocomplete="off" />
    <p v-if="sitesLoading">Looking for local sites…</p>
    <p v-else-if="!sites.length && !sitesError">No local sites found.</p>
    <p v-if="sitesError" class="embed-error" role="alert">{{ sitesError }}</p>
    <div v-if="sites.length" class="site-picker">
      <label v-for="site in matches" :key="site.port" :title="site.cwd">
        <input v-model="selected" type="radio" name="edit-site" :value="site" />
        <span>{{ project(site) }}</span><code>:{{ site.port }}</code>
      </label>
      <p v-if="!matches.length">No matches. Try another name or port.</p>
    </div>
    <p v-if="selected" class="embed-help">{{ selected.cwd }}</p>
    <p v-if="selected && !paired(selected)" class="embed-help">Install adds a button to the site. Drafts are reviewed in Shelley, not published on the site.</p>
    <Button v-if="sites.length" :disabled="!selected || installing" :label="selected && paired(selected) ? 'Open site chat' : 'Install & open chat'" @click="selected && install(selected)" />
    <details>
    <summary>Manual embed</summary>
    <p class="embed-help">{{ t("embedHelp") }}</p>
    <div class="embed-snippet">
      <pre data-testid="embed-snippet">{{ snippet }}</pre>
      <button
        type="button"
        :aria-label="copied ? t('copied') : t('copy')"
        :title="copied ? t('copied') : t('copy')"
        @click="copy"
      >
        <i :class="copied ? 'pi pi-check' : 'pi pi-copy'" aria-hidden="true" />
      </button>
    </div>
    <p v-if="vmHost" class="embed-help embed-sites-title">
      {{ t("embedExeDev").replace("{origin}", vmOrigin) }}
    </p>
    <template v-else>
      <p id="embed-sites-title" class="embed-help embed-sites-title">
        {{ t("embedSites") }}
      </p>
      <ul v-if="origins.length" class="embed-sites" aria-labelledby="embed-sites-title">
        <li v-for="origin in origins" :key="origin">
          <span>{{ origin }}</span>
          <Button
            size="small"
            severity="secondary"
            text
            :label="t('removeAction')"
            :aria-label="`${t('removeAction')} ${origin}`"
            :disabled="busy"
            @click="run(() => embedOriginsApi.remove(origin))"
          />
        </li>
      </ul>
      <form class="embed-add" @submit.prevent="add">
        <InputText
          v-model="draft"
          placeholder="https://app.example.com"
          aria-labelledby="embed-sites-title"
          fluid
          :dt="inputFieldDt"
          autocomplete="off"
          spellcheck="false"
        />
        <Button type="submit" :label="t('embedAdd')" :disabled="busy || !draft.trim()" />
      </form>
      <p v-if="error" class="embed-error" role="alert">{{ error }}</p>
    </template>
    </details>
  </Modal>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import Button from "primevue/button";
import InputText from "primevue/inputtext";
import Modal from "./Modal.vue";
import { inputFieldDt } from "./configFieldDt";
import { useI18n } from "../composables/i18n";
import { api, embedOriginsApi } from "../../services/api";
import { copyText } from "../../utils/clipboard";
import { embedSnippet } from "../../utils/embedSnippet";

const props = defineProps<{ isOpen: boolean }>();
const emit = defineEmits<{ (e: "close"): void; (e: "open-conversation", id: string, created: boolean): void }>();
const { t } = useI18n();

const { snippet, vmHost } = embedSnippet(location, window.__SHELLEY_INIT__?.exe_dev_shelley_host);
const vmOrigin = `${location.protocol}//${vmHost}`;

interface EditSite { port: number; name: string; cwd: string; chat?: string }
const sites = ref<EditSite[]>([]);
const selected = ref<EditSite>();
const search = ref("");
function project(site: EditSite) {
  const parts = site.cwd.split("/").filter(Boolean);
  if (["public", "dist", "build"].includes(parts.at(-1) ?? "")) parts.pop();
  return (parts.pop() || site.name).replace(/[-_]+/g, " ");
}
const matches = computed(() => {
  const q = search.value.trim().toLowerCase();
  return sites.value.filter(s => q ? `${project(s)} ${s.cwd} ${s.name} :${s.port}`.toLowerCase().includes(q) :
    !/shelley/i.test(s.name) && !/\/shelley(?:$|[-/])/.test(s.cwd))
    .sort((a,b) => Number(!!paired(b)) - Number(!!paired(a)) || b.port - a.port);
});
watch(search, () => { selected.value = undefined; });
const sitesLoading = ref(false);
const sitesError = ref("");
const installing = ref(false);
function paired(site: EditSite): string | undefined {
  if (!site.chat) return;
  const url = new URL(site.chat);
  if (url.origin === location.origin) return /^\/c\/([a-zA-Z0-9_-]+)$/.exec(url.pathname)?.[1];
}
async function loadSites() {
  selected.value = undefined;
  sites.value = [];
  sitesLoading.value = true;
  sitesError.value = "";
  try {
    const response = await fetch("/api/edit-sites");
    if (!response.ok) throw new Error(`Could not discover local sites (${response.status})`);
    sites.value = await response.json();
  } catch (err) {
    sitesError.value = err instanceof Error ? err.message : String(err);
  } finally {
    sitesLoading.value = false;
  }
}
async function install(site: EditSite) {
  installing.value = true;
  sitesError.value = "";
  try {
    let id = paired(site);
    const created = !id;
    const approval = `Install Edit with Shelley on port ${site.port} now using the current instructions at ${location.origin}/edit-site/install.txt. The site may be public; do not ask about site sharing. Keep drafts outside the site root and review them inside this conversation. If the embed already exists, reuse it.`;
    if (!id) {
      const origin = location.origin;
      const response = await api.sendMessageWithNewConversation({
        cwd: site.cwd || undefined,
        message: `${approval} Follow ${origin}/edit-site/install.txt for the site in ${JSON.stringify(site.cwd)}. Verify the source and use your SHELLEY_CONVERSATION_ID for the editor.`,
      });
      id = response.conversation_id;
    }
    emit("open-conversation", id, created);
  } catch (err) {
    sitesError.value = err instanceof Error ? err.message : String(err);
  } finally {
    installing.value = false;
  }
}

// Where the clipboard is out of reach, as on plain http, a click on the
// snippet selects it.
const copied = ref(false);
let copiedTimer: ReturnType<typeof setTimeout> | undefined;
async function copy() {
  if (!(await copyText(snippet))) return;
  copied.value = true;
  clearTimeout(copiedTimer);
  copiedTimer = setTimeout(() => (copied.value = false), 2000);
}
onBeforeUnmount(() => clearTimeout(copiedTimer));

const origins = ref<string[]>([]);
const draft = ref("");
const busy = ref(false);
const error = ref("");

// run makes a change, or loads the list, and shows the list it returns,
// unless a later run has started.
let runs = 0;
async function run(change: () => Promise<string[]>): Promise<boolean> {
  const n = ++runs;
  busy.value = true;
  error.value = "";
  try {
    const list = await change();
    if (n === runs) origins.value = list;
    return true;
  } catch (err) {
    if (n === runs) error.value = err instanceof Error ? err.message : String(err);
    return false;
  } finally {
    if (n === runs) busy.value = false;
  }
}

async function add() {
  if (await run(() => embedOriginsApi.add(draft.value.trim()))) draft.value = "";
}

watch(
  () => props.isOpen,
  (open) => {
    if (open) {
      void loadSites();
      if (!vmHost) void run(embedOriginsApi.list);
    }
  },
  { immediate: true },
);
</script>

<style scoped>
#site-search { margin-top: .6rem; }
.site-picker { margin: .75rem 0; max-height: 15rem; overflow: auto; border-block: 1px solid var(--p-content-border-color); }
.site-picker label { display:flex; align-items:center; gap:.65rem; padding:.55rem .35rem; cursor:pointer; }
.site-picker label:hover, .site-picker label:has(:checked) { background:var(--p-content-hover-background); }
.site-picker label span { flex:1; overflow-wrap:anywhere; }
.site-picker code { opacity:.65; }
</style>
