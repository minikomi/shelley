<template>
  <article :class="{ standalone: standalone && tree.files && tree.head }" :title="tree.gitRoot">
    <h3 v-if="tree.subject && !inline" class="tip-subject">{{ tree.subject }}</h3>
    <div class="branch-tip" :class="{ upstream: tree.atRef }">
      <strong>{{ tree.branch === '(detached)' ? 'Detached HEAD' : tree.branch }}</strong>
      <small v-if="latest || tree.worktree" :title="tree.gitRoot">{{ label }}</small>
      <button v-if="tree.head && !inline" type="button" :aria-label="`Diff for tip ${tree.head.slice(0, 8)}`" :title="tree.subject"
        @click="emit('diff')">
        {{ tree.atRef || 'Tip' }} <code>{{ tree.head.slice(0, 8) }}</code>
      </button>
      <span v-else-if="!tree.head">No commits yet</span>
    </div>
    <button v-if="tree.files" type="button" class="pending" @click="emit('working')">
      {{ tree.files }} uncommitted {{ tree.files === 1 ? 'file' : 'files' }} ›
    </button>
    <span v-else-if="standalone">Working tree clean</span>
    <p v-if="tree.historyNotice" class="history-notice">{{ tree.historyNotice }}</p>
    <span v-if="tree.samePatch">Same patch as <code>{{ tree.anchor?.slice(0, 8) }}</code> after rebase</span>
    <span v-if="tree.rebased">Branch rebased since this chat’s commit</span>
  </article>
</template>

<script setup lang="ts">
import type { GraphCommit, GraphLabel } from "./chatGraphLanes";

export type WorkingTree = { workspaceOnly?: boolean; historyNotice?: string; amendments?: GraphCommit[]; rebased?: boolean; samePatch?: boolean; graphRoot?: string; anchor?: string; newer?: GraphLabel[]; gitRoot: string; worktree?: boolean; branch: string; head: string; tipAncestor?: string; tipGap?: number; files: number; atRef?: string; subject?: string };
defineProps<{ tree: WorkingTree; label: string; latest?: boolean; inline?: boolean; standalone?: boolean }>();
const emit = defineEmits<{ diff: []; working: [] }>();
</script>
