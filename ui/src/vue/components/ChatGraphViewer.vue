<template>
  <div v-if="isOpen" v-show="!suspended" class="diff-viewer-overlay" @click.self="emit('close')">
    <section ref="dialog" class="chat-graph" role="dialog" aria-modal="true" aria-label="Changes from this chat" tabindex="-1">
      <header>
        <h2 class="branch-heading">Changes<span> from this chat</span></h2>
        <button v-if="hasActivity" type="button" class="activity-toggle" :aria-pressed="byCommit"
          title="Show all Git activity in this chat" @click="changeScope(!byCommit)">
          <span aria-hidden="true"></span>All Git activity
        </button>
        <button type="button" class="refresh-graph" aria-label="Refresh graph" title="Refresh graph"
          :disabled="busy" :aria-busy="busy" @click="loadGraph('refresh')">
          <i class="pi pi-refresh" :class="{ 'pi-spin': busy }" aria-hidden="true" />
        </button>
        <button type="button" aria-label="Close" @click="emit('close')">×</button>
      </header>
      <p v-if="error" class="status" role="alert">{{ error }}</p>
      <p v-else-if="!snapshot" class="status">Building the graph…</p>
      <p v-else-if="!snapshot.graphs?.length && !snapshot.working?.length && !snapshot.investigation && !snapshot.latestChecks?.length && !snapshot.checks?.length && !snapshot.narrativeState" class="status">No Git changes are linked to this chat yet.</p>
      <template v-if="snapshot">
        <p v-if="snapshot.narrativeState === 'failed'" class="annotation-state" role="status">Couldn’t load chat excerpts.</p>
        <p v-else-if="!snapshot.graphs?.length && !snapshot.investigation && snapshot.narrativeState === 'writing'" class="annotation-state" role="status">Finding relevant messages…</p>
        <template v-for="(section, index) in sections" :key="index">
          <h3 v-if="index && section.repos.length && !byCommit" class="earlier">Earlier work in this chat</h3>
          <section v-if="section.trees.length" class="working-branches" aria-label="Checkout branches">
            <ChatCheckout v-for="tree in section.trees" :key="tree.gitRoot" :tree="tree" :label="checkoutLabel(tree)"
              :latest="tree === working[0]" :inline="tree === inlineTip" :standalone="!graphs.length"
              @diff="openTip(tree)" @working="reviewWorking(tree)" />
            <p v-if="!graphs.length && !index" class="checkout-note">No commits linked to this chat yet.</p>
          </section>
          <GraphChecks v-if="!index && snapshot.latestChecks?.length" :checks="byCommit ? snapshot.latestChecks : latestChecks" class="other-checks"
            label="Latest checks in chat" @jump="emit('jump', $event.id, $event)" />
          <div v-for="g in section.repos" :key="g.gitRoot">
            <h3 v-if="graphs.length > 1 && (index || byCommit || !working.length)" :title="g.gitRoot">{{ g.gitRoot.split('/').pop() }}</h3>
            <ChatBranches :tip="index ? undefined : inlineTip ?? section.matched" :earlier="!!index" :commits="g.commits" :problems="g.problems" :target="g.target" :by-commit="byCommit"
              :selected="selection?.root === g.gitRoot ? selection.oid : ''"
              @select="selection = { root: g.gitRoot, oid: $event }"
              @by-commit="changeScope(true)"
              @jump="(id, source) => emit('jump', id, source)"
              @diff="(rows, i) => emit('open-diff', inlineTip && inlineTip.head === rows[i].oid ? inlineTip.gitRoot : g.gitRoot, rows, i)">
              <template #checkout="{ oid }">
                <div v-for="tree in g.checkouts.filter(t => (t.amendments?.[0]?.oid ?? t.anchor) === oid)"
                  :key="tree.gitRoot" class="branch-checkout" :title="tree.gitRoot">
                  <template v-if="tree !== working[0] || tree === section.matched">
                    <button v-if="tree.samePatch" type="button" :title="tree.subject" @click="openTip(tree)">
                      Same patch after rebase <code>Tip {{ tree.head.slice(0, 8) }}</code>
                    </button>
                    <span v-if="tree.worktree || tree.samePatch" class="worktree-label">{{ checkoutLabel(tree) }}</span>
                    <button v-if="tree.files" type="button" @click="reviewWorking(tree)">
                      {{ tree.files }} uncommitted {{ tree.files === 1 ? 'file' : 'files' }} ›
                    </button>
                    <p v-if="tree.historyNotice" class="history-notice">{{ tree.historyNotice }}</p>
                  </template>
                  <template v-if="tree.newer?.length">
                    <span>{{ tree.newer.length === 3 ? 'Latest on' : 'Newer on' }} {{ tree.branch }}</span>
                    <button v-for="(commit, i) in tree.newer" :key="commit.oid" type="button"
                      @click="emit('open-diff', tree.gitRoot, tree.newer!, i)">
                      {{ commit.subject }} <code>{{ commit.oid === tree.head ? 'Tip ' : '' }}{{ commit.oid.slice(0, 8) }}</code>
                    </button>
                  </template>
                </div>
              </template>
            </ChatBranches>
          </div>
        </template>
        <section v-if="snapshot.investigation" class="investigation">
          <h3>Investigation</h3>
          <button v-for="finding in snapshot.investigation" :key="finding.id + finding.text"
            type="button" class="finding" @click="emit('jump', finding.id)">{{ finding.text }}&nbsp;↗</button>
        </section>
        <button v-if="manyChecks && !byCommit" type="button" class="check-summary" @click="showChecks">
          {{ snapshot.checks?.length }} unlinked checks · <span :class="{failed: failures.length}">{{ checkSummary }}</span> ›
        </button>
        <GraphChecks v-else-if="snapshot.checks?.length" id="chat-unlinked-checks" :checks="snapshot.checks" class="other-checks"
          label="Checks without a linked commit" @jump="emit('jump', $event.id, $event)" />
        <section v-if="checkoutNow" class="working-branches checkout-now">
          <h3>Checkout now</h3>
          <p v-if="checkoutNow.workspaceOnly">No edits or commits linked here. Files below may be from other work.</p>
          <ChatCheckout :tree="checkoutNow" :label="checkoutLabel(checkoutNow)" latest
            @diff="openTip(checkoutNow)" @working="reviewWorking(checkoutNow)" />
          <p v-if="checkoutNow.tipAncestor" class="checkout-note">
            {{ (checkoutNow.tipGap ?? 0) + 1 }} {{ checkoutNow.tipGap ? 'commits' : 'commit' }} after <code>{{ checkoutNow.tipAncestor.slice(0, 8) }}</code>
          </p>
        </section>
        <section v-if="graphs.length && otherCheckouts.length" class="working-trees">
          <h3>Uncommitted files by checkout</h3>
          <p>These checkouts may include edits made outside this chat.</p>
          <button v-for="tree in otherCheckouts" :key="tree.gitRoot" type="button" class="working-tree"
            :title="tree.gitRoot" @click="reviewWorking(tree)">
            <span>
              {{ tree.branch }} <code>{{ tree.head.slice(0, 8) }}</code>
              <small class="worktree-label">{{ checkoutLabel(tree) }}</small>
            </span>
            <span>{{ tree.files }} {{ tree.files === 1 ? 'file' : 'files' }} ›</span>
          </button>
        </section>
      </template>
      <p v-if="snapshot?.notice || snapshot?.unresolved" class="status">{{ snapshot.notice || 'Some changes could not be attributed.' }}</p>
      <footer><button type="button" @click="emit('open-git-graph')">Full Git graph</button></footer>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, shallowRef, watch } from "vue";
import ChatCheckout, { type WorkingTree } from "./ChatCheckout.vue";
import ChatBranches from "./ChatBranches.vue";
import { checkoutHistory, graphChapters, hasExtraActivity, withAmendments } from "./chatGraphGroups";
import GraphChecks from "./GraphChecks.vue";
import type { GraphCommit, GraphLabel, GraphSource } from "./chatGraphLanes";

type Graph = { gitRoot: string; target: string; commits: GraphCommit[] };
type Investigation = NonNullable<GraphCommit["result"]>[];
type Snapshot = { graphs: Graph[]; latestChecks?: GraphCommit["checks"]; checks?: GraphCommit["checks"]; investigation?: Investigation; working?: WorkingTree[]; narrativeState?: string; notice?: string; unresolved: number; version: string };
const props = defineProps<{ conversationId?: string; isOpen: boolean; suspended?: boolean }>();
const emit = defineEmits<{ close: []; jump: [id: string, source?: GraphSource]; "open-git-graph": []; "open-diff": [root: string, commits: GraphLabel[], index: number] }>();
const snapshot = shallowRef<Snapshot | null>(null);
const error = ref("");
const refreshing = ref(false);
const busy = computed(() => refreshing.value || snapshot.value?.narrativeState === "writing");
const dialog = ref<HTMLElement>();
const working = computed(() => snapshot.value?.working ?? []);
const byCommit = ref(false);
const graphs = computed(() => (snapshot.value?.graphs ?? []).map(g => {
  const checkouts = working.value.filter(t => t.anchor && t.graphRoot === g.gitRoot);
  const commits = withAmendments(g.commits, checkouts);
  return { ...g, commits, checkouts, problems: graphChapters(commits, false, checkouts.map(t => t.anchor!)) };
}));
function idleCheckout(tree: WorkingTree) {
  return tree.graphRoot && !tree.anchor && !tree.files && !tree.historyNotice;
}
const checkoutNow = computed(() => {
  const latest = working.value[0];
  return latest && !latest.anchor && (graphs.value.length || latest.workspaceOnly) ? latest : undefined;
});
const sections = computed(() => {
  const [latest, ...others] = working.value;
  const { current, earlier } = checkoutHistory(graphs.value, latest, byCommit.value);
  const lead = current[0]?.problems[0]?.lead;
  const landedTip = latest && latest.anchor === latest.head && current[0]?.problems[0]?.range.some(c =>
    c.oid === latest.head && c.same && c.matchOid === lead?.oid);
  const matched = !byCommit.value && (landedTip || (latest?.samePatch && latest.subject && latest.subject === lead?.subject)) ? latest : undefined;
  return [
    { trees: latest && !checkoutNow.value && !matched ? [latest] : [], repos: current, matched },
    { trees: others.filter(t => !t.anchor && (!graphs.value.length || (t.graphRoot && (byCommit.value || !idleCheckout(t))))), repos: earlier },
  ];
});
const inlineTip = computed(() => {
  const latest = working.value[0];
  return !byCommit.value && latest?.head === sections.value[0].repos[0]?.problems[0]?.lead.oid ? latest : undefined;
});
const otherCheckouts = computed(() => working.value.filter(t => t !== working.value[0] && !t.graphRoot && t.files));
const manyChecks = computed(() => (snapshot.value?.checks?.length ?? 0) > 3);
const failures = computed(() => snapshot.value?.checks?.filter(c => !c.passed) ?? []);
const checkSummary = computed(() => {
  const failed = failures.value;
  if (!failed.length) return "all passed";
  const suites = [...new Set(failed.map(c => c.name))];
  return suites.length === 1 ? `${suites[0]} failed ${failed.length === 1 ? "once" : failed.length + " times"}` : `${failed.length} failed`;
});
const latestChecks = computed(() => snapshot.value?.latestChecks?.filter(c => !c.earlier) ?? []);
const hasActivity = computed(() => working.value.slice(1).some(idleCheckout) || latestChecks.value.length < (snapshot.value?.latestChecks?.length ?? 0) || manyChecks.value || graphs.value.some(g => hasExtraActivity(g.problems)));
watch(hasActivity, available => { if (!available) byCommit.value = false; });
const selection = ref<{ root: string; oid: string }>();

function checkoutLabel(tree: WorkingTree) {
  const label = tree.worktree ? "worktree" : "checkout";
  if (tree.workspaceOnly) return "Working directory · " + tree.gitRoot.split("/").pop();
  return (tree === working.value[0] ? "Latest " : "Linked ") + label + " · " + tree.gitRoot.split("/").pop();
}

function openTip(tree: WorkingTree) {
  emit('open-diff', tree.gitRoot, [{ oid: tree.head, subject: tree.subject || tree.head }], 0);
}

function reviewWorking(tree: WorkingTree) {
  emit("open-diff", tree.gitRoot, [{oid: "working", subject: "Uncommitted changes"}], 0);
}

async function showChecks() {
  await changeScope(true);
  dialog.value?.querySelector("#chat-unlinked-checks")?.scrollIntoView({block:"center"});
}

async function changeScope(commit: boolean) {
  if (commit === byCommit.value) return;
  byCommit.value = commit;
  await nextTick();
  const row = dialog.value?.querySelector(".point.selected");
  if (row) row.scrollIntoView({ block: "start" });
  else dialog.value?.scrollTo(0, 0);
}

// The viewer is keyed by conversation. Prefetch once, then refresh while visible.
let request: AbortController | undefined;
let pending = false;
async function loadGraph(mode: "prefetch" | "open" | "refresh") {
  if (props.suspended || !props.conversationId || document.hidden) return;
  const force = mode === "refresh";
  if (request && !force) { pending = true; return; }
  request?.abort();
  request = new AbortController();
  const { signal } = request;
  refreshing.value = force;
  try {
    const params = new URLSearchParams({ chat: props.conversationId });
    if (!force && snapshot.value?.version) params.set("version", snapshot.value.version);
    if (mode === "prefetch") params.set("prefetch", "1");
    const response = await fetch(`/api/chat-graph?${params}`, {
      method: force ? "POST" : "GET", signal, priority: mode === "prefetch" ? "low" : "auto",
    });
    if (!response.ok) throw new Error(`Failed to get chat graph (${response.status})`);
    const next = response.status === 204 ? snapshot.value : await response.json();
    if (!signal.aborted) {
      snapshot.value = next;
      error.value = "";
    }
  } catch (cause) {
    if (!signal.aborted) error.value = String(cause);
  } finally {
    if (!signal.aborted) {
      request = undefined;
      refreshing.value = false;
      if (pending && props.isOpen) void loadGraph("open");
      pending = false;
    }
  }
}
if (!props.isOpen) void loadGraph("prefetch");
onBeforeUnmount(() => request?.abort());
watch(() => props.isOpen && !props.suspended, (visible, _, cleanup) => {
  if (!visible) return;
  void nextTick(() => dialog.value?.focus({ preventScroll: true }));
  const refresh = () => void loadGraph("open");
  refresh();
  const events = new AbortController();
  const { signal } = events;
  window.addEventListener("focus", refresh, { signal });
  document.addEventListener("visibilitychange", refresh, { signal });
  window.addEventListener("shelley:chat-graph", event => {
    const changed = (event as CustomEvent<string | null>).detail;
    if (!changed || changed === props.conversationId) refresh();
  }, { signal });
  window.addEventListener("keydown", event => {
    if (event.key !== "Escape") return;
    event.stopPropagation();
    emit("close");
  }, { signal, capture: true });
  cleanup(() => events.abort());
}, { immediate: true });
</script>

<style>
.chat-graph {
  --green:#007962; --purple:#7650b9; --red:#b3382c; --blue:#2560a6;
  --say:color-mix(in srgb,#236fb5 11%,transparent);
  --mute:color-mix(in srgb,var(--text-primary) 28%,var(--text-secondary));
  --rule:color-mix(in srgb,currentColor 13%,transparent);
  width:min(100%,680px); max-height:94dvh; overflow:auto; overscroll-behavior:contain;
  background:var(--bg-base); color:var(--text-primary); border-radius:14px;
  padding:0 16px 16px; outline:none; font-size:14px; line-height:20px; box-sizing:border-box;
}
.dark .chat-graph { --green:#5cdabb; --purple:#c4a0ff; --red:#ff9c8f; --blue:#95c8ff; --say:color-mix(in srgb,#82bcfc 20%,transparent); }
.chat-graph button { background:none; border:0; color:inherit; font:inherit; text-align:left; padding:0; cursor:pointer; }
.chat-graph header { position:sticky; top:0; z-index:2; display:flex; flex-wrap:wrap; gap:6px; align-items:center; justify-content:space-between; padding:10px 0 8px; background:var(--bg-base); color:var(--mute); }
.chat-graph header > button { margin-right:-8px; padding:6px 8px; font-size:24px; line-height:1; }
.chat-graph .refresh-graph { display:grid; place-items:center; width:40px; height:40px; margin:0; font-size:16px; }
.chat-graph .refresh-graph:disabled { cursor:progress; }
.chat-graph .refresh-graph:hover { color:var(--text-primary); }
.chat-graph header .activity-toggle {
  display:inline-flex; align-items:center; gap:6px; min-height:36px; padding:0 4px;
  margin:0; white-space:nowrap; font-size:12px; font-weight:500; border-radius:6px;
}
.chat-graph .activity-toggle:hover { background:var(--rule); }
.chat-graph .activity-toggle span {
  display:flex; align-items:center; width:22px; height:14px; padding:2px; box-sizing:border-box;
  border-radius:9px; background:var(--mute);
}
.chat-graph .activity-toggle span::after {
  content:""; width:10px; height:10px; border-radius:50%; background:var(--bg-base);
}
.chat-graph .activity-toggle[aria-pressed=true] { color:var(--blue); }
.chat-graph .activity-toggle[aria-pressed=true] span { background:currentColor; justify-content:flex-end; }
@media (max-width:455px) {
  .chat-graph header:has(.activity-toggle) .branch-heading span { display:none; }
}
.chat-graph h2,.chat-graph h3 { margin:0; font:inherit; font-weight:600; letter-spacing:0; }
.chat-graph h3 { padding:8px 0; }
.chat-graph p { margin:0; color:var(--mute); overflow-wrap:anywhere; }
.chat-graph .status { padding:10px 0; font-size:13px; }
.chat-graph code { background:none; padding:0; color:inherit; font:12px/20px ui-monospace,monospace; }

.chat-graph .say { display:block; width:fit-content; max-width:100%; box-sizing:border-box; margin-top:5px; padding:4px 10px; border-radius:11px 11px 11px 4px; background:var(--say); font-size:13px; line-height:18px; overflow-wrap:anywhere; }
.chat-graph footer { display:flex; justify-content:flex-end; padding-top:12px; border-top:1px solid var(--rule); font-size:13px; color:var(--mute); }
.chat-graph footer button:hover { text-decoration:underline; }
.chat-graph h2.branch-heading { margin-right:auto; font-size:19px; color:var(--text-primary); letter-spacing:-.5px; }
.chat-graph .annotation-state { font-size:13px; padding:7px 0 12px; }
.chat-graph .investigation { padding:4px 0 14px; overflow-wrap:anywhere; }
.chat-graph .earlier,.chat-graph .investigation h3 { color:var(--mute); font-size:13px; }
.chat-graph .finding { display:block; width:100%; padding:7px 0; color:var(--mute); }
.chat-graph .finding:hover { text-decoration:underline; }
.chat-graph .check-summary { color:var(--mute); font-size:13px; padding:10px 0 14px; }
.chat-graph .check-summary .failed { color:var(--red); }
.chat-graph .other-checks { padding:6px 0 10px; }
.chat-graph .working-branches + .other-checks { margin:0; padding-top:0; }
.chat-graph .branch-checkout { font-size:12px; color:var(--mute); }
.chat-graph .branch-checkout button { display:flex; width:100%; justify-content:space-between; gap:10px; padding:4px 0; color:var(--blue); overflow-wrap:anywhere; }
.chat-graph .branch-checkout button code { flex:none; }
.chat-graph .branch-checkout button:hover { text-decoration:underline; }
.chat-graph .worktree-label { display:block; color:var(--mute); font-size:12px; }
.chat-graph .working-branches { border-top:1px solid var(--rule); color:var(--mute); font-size:12px; }
.checkout-now > h3 { padding-top:10px; }
.working-branches article { padding:9px 0; overflow-wrap:anywhere; }
.working-branches .tip-subject { padding:0 0 2px; color:var(--text-primary); font-size:15px; order:-2; }
.checkout-now .tip-subject { font:inherit; color:inherit; }
.working-branches .standalone { display:flex; flex-direction:column; padding-left:20px; }
.standalone .pending { order:-1; }
.standalone .pending,.standalone .branch-tip { position:relative; }
.standalone .pending::before,.standalone .branch-tip::before { content:""; position:absolute; left:-18px; top:5px; width:7px; height:7px; border:2px solid var(--purple); border-radius:50%; }
.standalone .pending::after { content:""; position:absolute; left:-14px; top:14px; bottom:-6px; border-left:2px solid var(--purple); }
.standalone .branch-tip::before { background:var(--purple); }
.working-branches .branch-tip { display:grid; grid-template-columns:minmax(0,1fr) auto; align-items:baseline; column-gap:10px; }
.working-branches .branch-tip > :is(button,span) { grid-area:1/2; }
.working-branches strong { font-size:13px; color:var(--purple); font-weight:550; }
.working-branches .upstream strong { color:var(--green); }
.working-branches small { grid-column:1/-1; font:inherit; }
.working-branches .branch-tip:has(small:last-child) { display:flex; flex-wrap:wrap; }
.working-branches button { color:var(--blue); padding:3px 0; margin-right:8px; }
.working-branches .branch-tip button { margin:0 0 0 auto; flex:none; }
.working-branches .checkout-note { padding-bottom:10px; }
.working-branches button:hover { text-decoration:underline; }
.chat-graph .working-trees { border-top:1px solid var(--rule); padding:8px 0 14px; }
.chat-graph .working-trees p { font-size:13px; margin-bottom:4px; }
.chat-graph .working-tree { width:100%; display:flex; justify-content:space-between; align-items:center; gap:10px; padding:10px 0; overflow-wrap:anywhere; }
.chat-graph .working-tree code { font-size:12px; color:var(--mute); }
.chat-graph .working-tree span:last-child { white-space:nowrap; color:var(--blue); }
.chat-graph .working-tree:hover span:last-child { text-decoration:underline; }
@media (max-width:560px) {
  .chat-graph { max-height:100dvh; height:100%; border-radius:0; padding-bottom:24px; }
}
</style>
