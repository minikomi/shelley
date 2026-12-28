<template>
  <div ref="root" class="branches" :class="{ inline: !byCommit, earlier }">
    <nav v-if="!byCommit && !earlier && groups.length > 3" aria-label="Problems in this chat">
      <button v-for="g in groups" :key="g.lead.oid" type="button" @click="select(g.lead.oid, true)">
        <span>{{ g.title }}</span>
        <small :class="{ upstream: g.range.some(c => c.main) }">{{ location(g.range, g.lead) }} ↓</small>
      </button>
    </nav>
    <article v-for="(g, index) in groups" :key="g.id" :style="{ '--gutter': `${g.gutter}px` }">
      <div v-if="g.lead.rebasedOnto" class="divider rebase-divider">
        <span>↑ {{ g.lead.branch }}</span> rebased onto <code>{{ short(g.lead.rebasedOnto) }}</code>
      </div>
      <div v-else-if="sameBase(groups[index - 1]?.lead, g.lead)" class="divider">
        Different branch · same base
      </div>
      <div v-for="p in g.points" :key="p.id" class="point" :data-oid="p.base ? undefined : p.id"
        :class="{ main: p.c.main, base: p.base, selected: !p.base && (selected === p.id || p.omitted?.includes(selected)), traced: !p.base && trace.has(p.id) }">
        <span v-for="(line, i) in p.lines" :key="i" class="lane"
          :class="[line.kind, { dashed: line.dashed, compressed: line.compressed, main: line.main, left: line.dot !== undefined && line.lane < line.dot }]"
          :style="place(line, g.pitch, g.offset)" aria-hidden="true" />
        <span class="dot" aria-hidden="true" :style="{ left: `${6 + (p.lane - g.offset) * g.pitch}px` }" />
        <span v-if="p.base" class="base-label" :title="p.c.subject">Base <code>{{ short(p.id) }}</code></span>
        <template v-else>
          <div class="heading">
            <button v-if="byCommit || !p.mini" type="button" class="subject-button" :class="{ lead: !byCommit && p.c === g.lead }"
              :aria-expanded="expanded.has(p.id)" @click="toggle(p.id)">
              {{ p.c.subject }}
            </button>
            <button type="button" class="hash" :aria-label="`Diff for ${short(p.id)}`" :title="p.c.subject"
              @click="select(p.id); emit('diff', g.range, g.range.indexOf(p.c))"><span v-if="p.c.amendments?.atTip || tip?.head === p.id">Tip </span><code>{{ short(p.id) }}</code></button>
          </div>
          <div class="meta">
            <span v-if="p.c.main || (p.branch && (p.c.same || p.branch !== tip?.branch))" class="where">{{ p.c.main ? target : p.branch === 'main' ? 'Local main' : p.branch }}</span>
            <span v-if="p.beforeRebase" class="draft">Before rebase onto {{ short(p.beforeRebase) }}</span>
            <span v-if="p.before" class="draft">{{ p.before }}</span>
            <span v-if="!p.c.same && (!p.c.copyOf || byCommit) && (p.c === g.lead || p.c.added + p.c.removed >= 50 || p.c.amendments)" class="size"><b>+{{ p.c.added }}</b> <i>−{{ p.c.removed }}</i></span>
            <button v-if="p.c.match && p.c.matchOid && p.c.matchOid !== p.id" type="button" class="relation" :aria-expanded="expanded.has(p.id)"
              @click="toggle(p.id)">{{ !byCommit && p.c.same && p.c.matchOid === g.lead.oid ? 'Same patch ↑' : matchInfo(p.c)?.label + ' ' + short(p.c.matchOid) }}</button>
            <span v-if="p.c.copyOf" class="draft">Same patch as {{ short(p.c.copyOf) }}</span>
            <button v-if="p.copies" type="button" class="revisions" @click="select(p.copies[0].oid); emit('by-commit')">
              {{ p.copies.length === 1 ? 'Also at ' + short(p.copies[0].oid) : p.copies.length + ' other copies' }} ›
            </button>
            <button v-if="p.rebasedDraft" type="button" class="revisions" @click="select(p.rebasedDraft); emit('by-commit')">
              Rebased, then amended ›
            </button>
            <button v-for="action in p.actions?.filter(a => a !== rewriteAction(p.c) && (byCommit || a.label !== 'Amended'))" :key="`${action.id}:${action.toolUseId}:${action.label}`" type="button"
              class="action" @click="emit('jump', action.id, action)">{{ action.label }}&nbsp;↗</button>
            <button v-if="!byCommit && p.c.amendments" type="button" class="revisions" @click="select(p.id); emit('by-commit')">
              {{ p.c.amendments.versions.length - 1 }} {{ p.c.amendments.versions.length === 2 ? 'amendment' : 'amendments' }} ›
            </button>
            <button v-if="p.omitted" type="button" class="revisions" @click="select(p.omitted[0]); emit('by-commit')">
              {{ p.omitted.length }} earlier {{ p.omitted.length === 1 ? 'commit' : 'commits' }} ›
            </button>
          </div>
          <div v-if="p.c.rewrite && !p.c.rewrite.combined && (byCommit || p.c.rewrite.onto)" class="rewrite">
            <button v-if="rewriteAction(p.c)" type="button" class="action" @click="jumpRewrite(p.c)">{{ rewriteLabel(p.c.rewrite) }}&nbsp;↗</button>
            <span v-else>{{ rewriteLabel(p.c.rewrite) }}</span>
          </div>
          <slot name="checkout" :oid="p.id" />
          <div v-if="byCommit && p.c.amendments?.original && (!p.checks?.length || p.source.actions?.length || p.source.subject !== p.c.subject)" class="original">
            <span>Original commit</span>
            <button type="button" class="hash" :aria-label="`Diff for ${short(p.source.oid)}`" :title="p.source.subject"
              @click="select(p.id); emit('diff', p.c.amendments.versions, p.c.amendments.versions.length - 1)"><code>{{ short(p.source.oid) }}</code></button>
            <span v-if="p.source.subject !== p.c.subject">{{ p.source.subject }}</span>
            <button v-for="action in p.source.actions" :key="action.id" class="action" type="button"
              @click="emit('jump', action.id, action)">{{ action.label }}&nbsp;↗</button>
          </div>
          <button v-if="p.quote" type="button" class="say" @click="emit('jump', p.quote.id)">“{{ p.quote.text }}”&nbsp;↗</button>
          <button v-if="p.source.result" class="finding" :title="p.source.result.text"
            @click="emit('jump', p.source.result.id)"><span v-if="p.passed" class="passed">✓ {{ p.passed }}</span><template v-else>{{ p.source.result.text }}</template>&nbsp;↗</button>
          <GraphChecks v-if="p.checks?.length" :checks="p.checks" :label="p.c.amendments?.original ? 'Before original ' + short(p.source.oid) : p.c.supersededBy ? 'Before ' + short(p.source.oid) : 'Before commit'"
            @jump="emit('jump', $event.id, $event)" />
          <template v-for="copy in p.copies" :key="copy.oid">
            <GraphChecks v-if="copy.checks?.length" :checks="copy.checks" :label="'Before ' + short(copy.oid)"
              @jump="emit('jump', $event.id, $event)" />
          </template>
          <details v-if="byCommit && p.c.amendments" class="amendments" open>
            <summary title="Revision history">
              {{ p.c.amendments.versions.length - 1 }} {{ p.c.amendments.versions.length === 2 ? 'amendment' : 'amendments' }}
              <span v-if="!p.c.checks?.length"> · No checks linked to {{ p.c.amendments.atTip ? 'tip' : 'revision' }}</span>
            </summary>
            <div class="totals">Full patch size · Newest first</div>
            <button v-for="(edit,i) in p.c.amendments.versions" :key="edit.oid" type="button" class="edit"
              :aria-label="`Revision diff for ${short(edit.oid)}`" :title="edit.subject" @click="select(p.id); emit('diff',p.c.amendments.versions,i)">
              <span>{{ i === 0 ? 'Latest edit' : i === p.c.amendments.versions.length - 1 ? 'Original' : edit.subject === p.c.subject ? 'Revision ' + (p.c.amendments.versions.length - i) : edit.subject }}</span>
              <span class="size"><b>+{{ edit.added }}</b> <i>−{{ edit.removed }}</i></span>
              <code>{{ short(edit.oid) }}</code>
            </button>
          </details>
          <div v-if="expanded.has(p.id)" class="evidence">
            <button type="button" @click="emit('diff', g.range, g.range.indexOf(p.c))">View diff · {{ short(p.id) }} ↗</button>
            <p v-if="p.c.detail">{{ p.c.detail }}</p>
            <p v-if="p.c.match">{{ matchInfo(p.c)?.proof }}</p>
            <button v-if="p.source.chapter" type="button" @click="emit('jump',p.source.chapter.id)">Chapter · {{ p.source.chapter.text }} ↗</button>
            <div v-if="p.source.shots?.length" class="shots">
              <a v-for="path in p.source.shots" :key="path" :href="image(path)" target="_blank" rel="noopener"><img loading="lazy" :src="image(path)" alt="Screenshot from the chat" @error="hideBroken"></a>
            </div>
          </div>
        </template>
        <template v-if="byCommit || (!p.base && expanded.has(p.id))">
          <button v-if="p.gap === 1 && p.c.between?.length" type="button" class="between"
            @click="emit('diff', p.c.between, 0)">Via <code>{{ short(p.c.between[0].oid) }}</code> ↗</button>
          <details v-else-if="p.gap && p.c.between?.length" :open="gaps.has(p.id)" @toggle="gapChanged(p.id,$event)">
            <summary>{{ p.gap }} intervening {{ p.gap === 1 ? 'commit' : 'commits' }}</summary>
            <button v-for="(c,i) in p.c.between" :key="c.oid" type="button" @click="emit('diff', p.c.between!, i)">
              <code>{{ short(c.oid) }}</code> {{ c.subject }} ↗
            </button>
            <span v-if="p.gap > (p.c.between?.length ?? 0)">Showing the nearest {{ p.c.between?.length ?? 0 }}</span>
          </details>
          <span v-else-if="p.gap" class="between">{{ p.gap }} intervening {{ p.gap === 1 ? 'commit' : 'commits' }}</span>
        </template>
      </div>
      <button v-if="g.goal" type="button" class="say" @click="emit('jump', g.goal.id)">“{{ g.goal.text }}”&nbsp;↗</button>
    </article>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from "vue";
import { graphChapters } from "./chatGraphGroups";
import GraphChecks from "./GraphChecks.vue";
import type { GraphCommit, GraphLabel, GraphLine, GraphSource } from "./chatGraphLanes";

const props = defineProps<{ tip?: { head: string; branch: string }; earlier: boolean; problems: ReturnType<typeof graphChapters>; commits: GraphCommit[]; target: string; byCommit: boolean; selected: string }>();
const emit = defineEmits<{ select: [oid: string]; "by-commit": []; jump: [id: string, source?: GraphSource]; diff: [commits: GraphLabel[], index: number] }>();
const groups = computed(() => props.byCommit ? graphChapters(props.commits, true) : props.problems);
const short = (oid?: string) => oid?.slice(0, 8);
const root = ref<HTMLElement>();
const expanded = ref(new Set<string>());

const gaps = ref(new Set<string>());
const trace = computed(() => {
  const path = new Set([props.selected]);
  if (!props.selected) return path;
  for (let i = props.commits.length - 1; i >= 0; i--) {
    const c = props.commits[i];
    if (!c.base && c.carries?.some(id => path.has(id))) path.add(c.oid);
  }
  return path;
});

function sameBase(prev: GraphCommit | undefined, next: GraphCommit) {
  return prev?.parent && prev.parent === next.parent && !prev.skipped && !next.skipped &&
    prev.branch && next.branch && prev.branch !== next.branch && !next.main;
}

function rewriteLabel(r: NonNullable<GraphCommit["rewrite"]>) {
  return r.onto ? `Rebased onto ${r.target ? props.target : short(r.onto)}` : "Amended";
}
function rewriteAction(c: GraphCommit) {
  return c.rewrite && c.actions?.find(a => a.label === (c.rewrite?.onto ? "Rebased" : "Amended"));
}
function jumpRewrite(c: GraphCommit) {
  const action = rewriteAction(c);
  if (action) emit("jump", action.id, action);
}
function location(range: GraphCommit[], lead: GraphCommit) {
  if (range.some(c => c.main)) return `On ${props.target.split("/").pop()}`;
  if (range.some(c => c.match === "absorbed")) return "Included";
  return lead.branch === "detached HEAD" ? "Detached" : lead.branch === "main" ? "Local main" : "Branch";
}

function select(id: string, jump = false) {
  emit("select", id);
  if (jump) root.value?.querySelector(`[data-oid="${id}"]`)?.scrollIntoView({ block: "start" });
}
function toggle(id: string) {
  select(id);
  if (!expanded.value.delete(id)) expanded.value.add(id);
}
function gapChanged(id: string, event: Event) {
  if ((event.target as HTMLDetailsElement).open) gaps.value.add(id);
  else gaps.value.delete(id);
}
function matchInfo(c: GraphCommit) {
  const ref = `${short(c.matchOid)} on ${props.target}`;
  switch (c.match) {
    case "equivalent": return { label: "Same patch as", proof: `The patch ID matches ${ref}.` };
    case "sourced": return c.same
      ? { label: "Same patch as", proof: `${ref} credits this commit and the patch IDs match.` }
      : { label: "Recorded source ↑", proof: `${ref} credits this commit. The patch IDs could not be matched.` };
    case "absorbed": return { label: "Included ↑", proof: `Matching additions and deletions were found together in ${ref}. Git ancestry is shown separately.` };
    case "ancestor": return { label: `In ${props.target} history ↑`, proof: `Git records this commit as an ancestor of ${props.target}.` };
  }
}
const image = (path: string) => `/api/read?path=${encodeURIComponent(path)}`;
function hideBroken(event: Event) {
  (event.target as HTMLElement).parentElement!.hidden = true;
}

function place(line: GraphLine, pitch: number, offset: number) {
  const other = line.dot ?? line.lane;
  return {
    left: `${5 + (Math.min(other, line.lane) - offset) * pitch}px`,
    width: `${2 + Math.abs(other - line.lane) * pitch}px`,
  };
}
</script>

<style scoped>
.branches { overflow-wrap:anywhere; }
.branches details { font-size:12.5px; color:var(--mute); margin-top:3px; overflow-wrap:anywhere; }
.branches summary { cursor:pointer; padding:2px 0; }
.branches .size { font-variant-numeric:tabular-nums; white-space:nowrap; }
.branches .size b { color:var(--green); font-weight:400; }
.branches .size i { color:var(--red); font-style:normal; }
.branches .finding { grid-column:1/-1; display:block; width:100%; padding:3px 0; color:var(--mute); font-size:13px; line-height:19px; overflow-wrap:anywhere; }
.branches .shots { display:flex; gap:8px; margin-top:8px; }
.branches .shots img { display:block; width:84px; height:112px; object-fit:cover; object-position:top; border:1px solid var(--rule); border-radius:6px; }
.branches .between { display:block; padding:3px 0; color:var(--mute); font-size:12.5px; }
.branches nav { padding:4px 0 12px; }
.branches nav button { display:flex; width:100%; align-items:baseline; justify-content:space-between; gap:10px; padding:5px 2px; font-weight:550; line-height:19px; }
.branches nav span { min-width:0; overflow-wrap:anywhere; }
.branches nav small { white-space:nowrap; color:var(--purple); font-weight:500; }
.branches nav .upstream { color:var(--green); }
.branches article { border-top:1px solid var(--rule); padding:6px 0 12px; }
.branches article:has(> .divider) { border-top:0; padding-top:0; }
.divider { display:flex; align-items:center; flex-wrap:wrap; gap:5px; color:var(--mute); font-size:12px; line-height:18px; }
.divider span { min-width:0; color:var(--purple); font-weight:550; }
.divider::after { content:""; flex:1; border-top:1px solid var(--rule); }
.branches .point { padding:10px 0 8px var(--gutter); position:relative; min-width:0; scroll-margin-top:100px; }
/* Each row draws its own slice of the lanes, so rows can grow without measuring. */
.lane { --tone:var(--purple); position:absolute; top:0; bottom:0; box-sizing:border-box; border:0 solid var(--tone); border-left-width:2px; }
.lane.main { --tone:var(--green); }
.lane.dashed { border-style:dashed; }
.lane.in { bottom:auto; height:var(--axis,20px); }
.lane.out { top:var(--axis,20px); }
.lane.merge { bottom:auto; height:calc(var(--axis,20px) + 1px); border-width:0 2px 2px 0; border-bottom-right-radius:12px; }
.lane.merge.left { border-width:0 0 2px 2px; border-radius:0 0 0 12px; }
.lane.fork { top:19px; border-width:2px 2px 0 0; border-top-right-radius:12px; }
.lane.fork.left { border-width:2px 0 0 2px; border-radius:12px 0 0 0; }
.lane.join { top:19px; bottom:auto; height:0; border-width:2px 0 0; }
.lane.fork.dashed::before { content:""; position:absolute; left:6px; top:-4.5px; box-sizing:border-box; width:7px; height:7px; border:solid var(--tone); border-width:2px 0 0 2px; transform:rotate(-28deg); }
.lane.fork.left.dashed::before { right:6px; left:auto; transform:rotate(152deg); }
.dot { position:absolute; z-index:1; top:15px; width:10px; height:10px; margin-left:-5px; box-sizing:border-box; border-radius:50%; background:var(--purple); }
.main > .dot { background:var(--green); }
.base > .dot { top:calc(var(--axis,20px) - 4px); width:8px; height:8px; margin-left:-4px; background:var(--bg-base); border:2px solid var(--mute); }
.point .lane.compressed { border-style:dotted; }
.point.traced > .dot { box-shadow:0 0 0 4px color-mix(in srgb,var(--green) 15%,transparent); }
.point.selected > .dot { outline:2px solid var(--blue); outline-offset:2px; }
.point.selected .subject-button { color:var(--blue); }
.heading { display:flex; gap:8px; align-items:baseline; justify-content:space-between; }
.branches .subject-button { font-size:14px; line-height:20px; font-weight:580; letter-spacing:-.15px; min-width:0; overflow-wrap:anywhere; }
.branches .subject-button.lead { font-size:16px; font-weight:650; letter-spacing:-.3px; }
.subject-button::after { content:'›'; display:inline-block; margin-left:6px; color:var(--mute); }
.subject-button[aria-expanded=true]::after { transform:rotate(90deg); }
.branches .hash { flex:none; color:var(--blue); background:none; padding:0; }
.branches .hash > span { font-size:12px; color:var(--mute); }
.branches .hash code { font-size:11.5px; }
.meta,.base-label { display:flex; flex-wrap:wrap; align-items:baseline; gap:0 10px; color:var(--mute); font-size:12px; }
.meta { line-height:17px; margin-top:2px; }
.branches .meta .where { color:var(--purple); font-weight:500; }
.branches .main .meta .where { color:var(--green); }
.branches .relation { color:var(--green); }
.branches .rewrite { grid-column:1/-1; font-size:12px; line-height:18px; color:var(--mute); margin:3px 0; }
.branches .say { border-radius:2px 9px 9px 2px; border-left:2px solid var(--blue); }
.evidence { margin-top:6px; padding:6px 10px; border-left:2px solid var(--rule); font-size:13px; }
.evidence button,details button { display:block; width:100%; padding:3px 0; overflow-wrap:anywhere; }
.evidence button { color:var(--blue); }
.branches button:hover { text-decoration:underline; text-underline-offset:3px; }

.original,.branches .amendments { grid-column:1/-1; min-width:0; font-size:12px; color:var(--mute); }
.original { display:flex; flex-wrap:wrap; align-items:baseline; gap:0 5px; margin-top:4px; }
.branches .amendments { margin:2px 0; }
.amendments summary { width:fit-content; list-style:none; padding:5px 0; }
.amendments summary::-webkit-details-marker { display:none; }
.amendments summary::after { content:'›'; display:inline-block; margin-left:5px; color:var(--blue); font-size:15px; line-height:1; }
.amendments[open] summary::after { transform:rotate(90deg); }
.totals { border-top:1px solid var(--rule); padding-top:6px; }
.amendments .edit { display:flex; gap:10px; align-items:baseline; padding:5px 0; }
.edit span:first-child { flex:1; text-align:left; }
.edit code { color:var(--blue); }
.edit:last-child { border-top:1px solid var(--rule); }

.inline .point .lane.compressed { border-style:solid; }
.inline .point .lane.out.compressed { mask:linear-gradient(black,black) top / 100% calc(100% - 14px) no-repeat,repeating-linear-gradient(black 0 2px,transparent 2px 5px) bottom / 100% 14px no-repeat; }
.inline .point { padding-bottom:3px; }
.branches .point.base { padding-block:0; --axis:9px; }
.branches .base-label,.branches .base-label code { font:11px/18px ui-monospace,monospace; }
.branches .base-label { gap:5px; width:fit-content; }
.inline .subject-button:not(.lead) { font-size:13.5px; font-weight:560; }
.inline .subject-button,.inline .say,.inline .finding { text-wrap:pretty; }
.inline > article > .say { margin-left:24px; }
.inline .say { font-size:13px; line-height:18px; display:block; margin-top:6px; margin-bottom:2px; padding:4px 8px; }

.branches .action,.branches .revisions { color:var(--blue); font-size:12px; overflow-wrap:anywhere; }
.inline .point:not(.base) { display:flex; flex-wrap:wrap; align-items:baseline; column-gap:9px; }
.inline .heading,.inline .meta { display:contents; }
.inline .subject-button { order:-2; flex-basis:100%; line-height:21px; margin-bottom:2px; }
.inline .subject-button::after { display:none; }
.inline .where,.inline .draft,.inline .size { order:-1; }
.inline .hash code { font-size:12.5px; }
.inline .meta { font-size:13px; line-height:19px; }
.inline .meta .where { font-weight:570; }
.inline .between,.inline details,.inline .rewrite,.inline .graph-checks,.inline .evidence,.inline :slotted(.branch-checkout) { flex-basis:100%; min-width:0; }
.inline .passed { color:var(--green); font-weight:550; }
.inline.earlier article { padding:2px 0 8px; }
</style>
