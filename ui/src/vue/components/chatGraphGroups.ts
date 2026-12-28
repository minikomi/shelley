import { layoutLanes, type GraphCommit } from "./chatGraphLanes";

function append<T>(map: Map<string, T[]>, key: string, value: T) {
  const values = map.get(key) ?? [];
  values.push(value);
  map.set(key, values);
  return values;
}

// Reflog order is edit history, never ancestry. Only the latest edit shares the
// original's place in the graph, unless another Git edge needs both nodes.
export function withAmendments(
  commits: GraphCommit[],
  checkouts: { head: string; anchor?: string; amendments?: GraphCommit[] }[],
) {
  if (!checkouts.some((t) => t.amendments?.length)) return commits;
  return commits.flatMap((original) => {
    const checkout = checkouts.find((t) => t.anchor === original.oid);
    if (!checkout?.amendments?.length) return [original];
    const drafts = checkout.amendments;
    const separate = !!(
      original.main ||
      original.match ||
      (original.rewrite && !original.rewrite.combined) ||
      original.merges?.length ||
      commits.some((c) => c.parent === original.oid || c.carries?.includes(original.oid))
    );
    const tip: GraphCommit = {
      ...drafts[0],
      carries: separate ? undefined : original.carries,
      parent: original.parent,
      skipped: original.skipped,
      between: original.between,
      amendments: {
        atTip: checkout.head === drafts[0].oid,
        versions: [...drafts, original],
        original: separate ? undefined : original,
      },
    };
    return separate ? [tip, original] : [tip];
  });
}

function problems(work: GraphCommit[]) {
  const groups = new Map<string, GraphCommit[]>();
  const owner = new Map<string, string>();
  for (const c of work) {
    const key = c.main
      ? c.oid
      : owner.get(c.oid) || owner.get(c.copyOf ?? c.supersededBy ?? "") || c.oid;
    append(groups, key, c);
    owner.set(c.oid, key);
    for (const id of c.carries ?? []) owner.set(id, key);
    if (!c.main && c.parent && !owner.has(c.parent)) owner.set(c.parent, key);
  }
  return groups;
}

function request(c: GraphCommit) {
  const quote = (c.amendments?.original ?? c).quote;
  const text = quote?.text.replace(/\s*\[\/tmp\/shelley-uploads\/[^\]]+\]/g, "").trim();
  return quote && text ? { ...quote, text } : undefined;
}

function reportedPass(c: GraphCommit) {
  const match = c.result?.text.match(
    /^All ([\d,]+) ([\w.-]+) (?:browser )?tests passed on `?([a-f0-9]{7,40})`?(?:, including all [\d,]+ previously failing cases)?\.?$/i,
  );
  if (match && c.oid.startsWith(match[3]))
    return `${match[1]}/${match[1]} ${match[2]} tests passed`;
}

export function graphChapters(commits: GraphCommit[], byCommit = false, anchors: string[] = []) {
  const work = commits.filter((c) => !c.base);
  if (!work.length) return [];
  const byId = new Map(commits.map((c) => [c.oid, c]));
  const keep = new Set(anchors);
  const pinned = new Set(anchors);
  const children = new Set<string>();
  const before = new Map<string, string>();
  const rebasedDrafts = new Map<string, string>();
  for (const c of work) {
    if (c.parent) {
      if (children.has(c.parent)) keep.add(c.parent);
      children.add(c.parent);
    }
    for (const id of c.carries ?? []) keep.add(id);
    for (const id of c.merges ?? []) pinned.add(id);
    if (c.amendments || c.main || c.match || c.carries?.length || c.checks?.some((t) => !t.passed))
      keep.add(c.oid);
    if (c.rebasedOnto) keep.add(c.oid);
    const source = c.amendments?.original ?? c;
    const r = source.rewrite;
    if (r && !r.onto && !r.combined && byId.get(r.from)?.rewrite?.onto)
      rebasedDrafts.set(source.oid, r.from);
    if (r)
      before.set(
        r.from,
        r.combined
          ? `Combined into ${source === c ? "↑" : "original"} ${source.oid.slice(0, 8)}`
          : r.onto
            ? "Before rebase"
            : "Before amend",
      );
  }
  const groups = byCommit ? new Map([[work[0].oid, work]]) : problems(work);
  return Array.from(groups, ([id, group]) => {
    // Keep the entire group for quotes and the full graph. Only confirmed
    // drafts with no independent evidence can disappear from the overview.
    const members = new Set(group.map((c) => c.oid));
    const copies = new Map<string, GraphCommit[]>();
    const range = byCommit
      ? group
      : group.filter((c) => {
          const next = c.copyOf ?? c.supersededBy;
          if (
            !next ||
            !members.has(next) ||
            (c.copyOf && c.branch) ||
            c.main ||
            c.amendments ||
            c.result ||
            c.checks?.some((t) => !t.passed) ||
            pinned.has(c.oid) ||
            children.has(c.oid) ||
            c.merges?.length ||
            (c.rewrite?.onto && rebasedDrafts.get(next) !== c.oid) ||
            c.rebasedOnto
          )
            return true;
          const replacement = byId.get(next)!;
          if (c.same && !(replacement.same && replacement.matchOid === c.matchOid)) return true;
          if (c.same || c.copyOf) append(copies, next, c);
          return false;
        });
    const lead = range[0];
    let goal = !byCommit
      ? group
          .filter((c) => !lead.main || c.main || c.same || c.supersededBy)
          .map(request)
          .find(Boolean)
      : undefined;
    const title = lead.subject;
    const ids = new Set(range.map((c) => c.oid));
    const omitted = new Map<string, string[]>();
    const parents = new Map<string, string>();
    for (const c of range) {
      if (!ids.has(c.oid)) continue;
      let parent = c.parent;
      if (
        !byCommit &&
        work.length > 5 &&
        range.length >= 3 &&
        !c.main &&
        !c.rewrite &&
        !c.amendments
      ) {
        while (parent && ids.has(parent) && !keep.has(parent)) {
          const p = byId.get(parent)!;
          if (p.actions?.length || (p.branch && p.branch !== c.branch)) break;
          append(omitted, c.oid, parent);
          ids.delete(parent);
          parent = p.parent;
        }
      }
      if (parent) parents.set(c.oid, parent);
    }
    const context = new Set(parents.values());
    const inGraph = (oid: string) => byCommit || ids.has(oid) || context.has(oid);
    // A draft can reach the landing through its replacement. Draw that route
    // once, keeping the direct patch evidence and every actual merge.
    const carries = (c: GraphCommit, oid: string) => {
      if (!ids.has(oid)) return false;
      if (!c.main || c.merges?.includes(oid)) return true;
      const next = byId.get(oid)?.supersededBy;
      return !(
        next &&
        ids.has(next) &&
        byId.get(next)?.rewrite?.from === oid &&
        c.carries?.includes(next)
      );
    };
    const slice = commits
      .filter((c) => inGraph(c.oid))
      .map((c) => ({
        ...c,
        parent: ids.has(c.oid)
          ? parents.get(c.oid)
          : c.parent && inGraph(c.parent)
            ? c.parent
            : undefined,
        skipped: c.parent && parents.has(c.oid) && parents.get(c.oid) !== c.parent ? 1 : c.skipped,
        carries: ids.has(c.oid) ? c.carries?.filter((oid) => carries(c, oid)) : undefined,
      }));
    const { rows, width } = layoutLanes(slice);
    const offset = rows.some((r) => r.lane === 0) ? 0 : 1;
    const span = width - 1 - offset;
    const pitch = Math.min(14, 56 / Math.max(1, span)) * (byCommit || span === 1 ? 1 : 0.8);
    const seenRefs = new Set<string>();
    const subjects = new Set<string>();
    const rebases = new Set<string>();
    let extra = omitted.size > 0 || range.length !== group.length;
    const points = rows.map((row) => {
      const c = byId.get(row.id)!;
      const base = !ids.has(c.oid);
      const branch =
        !base && c.branch && (c.main || !seenRefs.has(c.branch)) ? c.branch : undefined;
      if (branch) seenRefs.add(branch);
      const duplicate =
        subjects.has(c.subject) && (c.matchOid || c.copyOf || c.rewrite?.onto || before.has(c.oid));
      const mini = c !== lead && !c.main && (c.same || duplicate);
      if (!base) subjects.add(c.subject);
      const source = c.amendments?.original ?? c;
      const draft = rebasedDrafts.get(source.oid);
      const actions = c.actions?.filter((a) => {
        if (byCommit || a.label !== "Rebased" || !a.toolUseId) return true;
        if (rebases.has(a.toolUseId)) return false;
        rebases.add(a.toolUseId);
        return true;
      });
      const quote =
        !base && (byCommit || (goal && source.quote?.id === goal.id)) ? request(c) : undefined;
      const checks =
        byCommit || c === lead || c.amendments || c.same
          ? source.checks
          : source.checks?.filter((t) => !t.passed);
      if (
        actions?.length !== c.actions?.length ||
        !!c.amendments ||
        (c.rewrite && !c.rewrite.onto && !c.rewrite.combined) ||
        c.actions?.some((a) => a.label === "Amended") ||
        (base
          ? !c.base
          : (source.quote && !quote && source.quote.id !== goal?.id) ||
            checks?.length !== source.checks?.length) ||
        (c.parent && !inGraph(c.parent)) ||
        c.merges?.some((id) => !inGraph(id))
      )
        extra = true;
      if (quote) goal = undefined;
      return {
        ...row,
        beforeRebase:
          c !== lead && (byCommit || c.rebasedOnto !== lead.oid) ? c.rebasedOnto : undefined,
        c,
        base,
        branch,
        mini: !!mini,
        source,
        actions,
        before: before.get(c.oid),
        rebasedDraft: draft && members.has(draft) && !ids.has(draft) ? draft : undefined,
        quote,
        passed: !byCommit && source === c ? reportedPass(c) : undefined,
        checks,
        copies: copies.get(row.id),
        omitted: omitted.get(row.id),
        gap: c.parent && inGraph(c.parent) ? c.skipped : undefined,
      };
    });
    return {
      id,
      lead,
      goal,
      title,
      extra,
      points,
      pitch,
      offset,
      gutter: 20 + pitch * span + (!byCommit && span === 1 ? 13 : 0),
      range,
    };
  });
}

// Move whole problems only. The full graph needs its original child-first order.
export function checkoutHistory<
  T extends { gitRoot: string; problems: ReturnType<typeof graphChapters> },
>(
  graphs: T[],
  latest:
    | {
        gitRoot: string;
        graphRoot?: string;
        head: string;
        anchor?: string;
        tipAncestor?: string;
        amendments?: GraphCommit[];
      }
    | undefined,
  byCommit: boolean,
) {
  if (!latest) return { current: graphs, earlier: [] };
  const root = latest.graphRoot ?? latest.gitRoot;
  const graph = graphs.find((g) => g.gitRoot === root);
  if (!graph) return { current: graphs, earlier: [] };
  const others = graphs.filter((g) => g !== graph);
  if (byCommit) return { current: [graph, ...others], earlier: [] };
  const oid = latest.amendments?.[0]?.oid ?? latest.anchor ?? latest.head;
  const active =
    graph.problems.find((g) => g.range.some((c) => c.oid === oid)) ??
    graph.problems.find((g) => g.lead.oid === latest.tipAncestor);
  if (!active) return { current: [graph, ...others], earlier: [] };
  const rest = graph.problems.filter((g) => g !== active);
  return {
    current: [{ ...graph, problems: [active] }],
    earlier: rest.length ? [{ ...graph, problems: rest }, ...others] : others,
  };
}

export function hasExtraActivity(groups: ReturnType<typeof graphChapters>) {
  let intervening = 0;
  for (const group of groups) {
    if (group.extra) return true;
    for (const c of group.range) intervening += c.between?.length ?? 0;
  }
  return intervening > 1;
}
