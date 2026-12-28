import assert from "node:assert/strict";
import {
  checkoutHistory,
  graphChapters,
  hasExtraActivity,
  withAmendments,
} from "./chatGraphGroups";
import type { GraphCommit } from "./chatGraphLanes";

function commit(oid: string, options: Partial<GraphCommit> = {}): GraphCommit {
  return { oid, subject: oid, added: 1, removed: 0, parent: "base", ...options };
}
const base = commit("base", { main: true, base: true, parent: undefined });
const checks = [
  { id: "build", name: "Build", passed: true },
  { id: "test", name: "Go tests", passed: false },
];
const quote = { id: "goal", text: "Stop the stutter" };
const ids = (group: ReturnType<typeof graphChapters>[number]) => group.points.map((p) => p.id);
const fork = { main: true, base: true };
const [landing, other] = graphChapters([
  commit("land", { main: true, parent: "fork", skipped: 2, carries: ["ready", "earlier"] }),
  commit("ready", { parent: "fork", same: true, match: "equivalent", matchOid: "land" }),
  commit("fork", fork),
  commit("earlier", { match: "absorbed", matchOid: "land" }),
  commit("other", { subject: "land" }),
  base,
]);
assert.deepEqual(ids(landing), ["land", "ready", "fork", "earlier", "base"]);
assert.equal(other.id, "other", "a subject alone cannot establish a landing");
assert.deepEqual(
  landing.range.map((c) => c.oid),
  ["land", "ready", "earlier"],
  "diff navigation skips bases",
);
assert.equal(landing.points[0].gap, 2);
assert(landing.points[0].lines.some((l) => l.kind === "fork" && l.dashed));

const matched = { branch: "topic", matchOid: "land", match: "absorbed" as const };
const drafts = [
  commit("land", { main: true, parent: "fork", carries: ["old", "local", "draft"] }),
  commit("old", { ...matched, supersededBy: "draft" }),
  commit("local", {
    ...matched,
    match: "sourced",
    parent: "fork",
    rebasedOnto: "land",
    same: true,
    rewrite: { from: "draft" },
    carries: ["draft"],
  }),
  commit("draft", { ...matched, parent: "fork", quote, supersededBy: "local" }),
  commit("fork", fork),
  base,
];
const [outcome] = graphChapters(drafts);
assert.deepEqual(ids(outcome), ["land", "local", "fork"]);
assert.deepEqual(outcome.range, [drafts[0], drafts[2]]);
assert.equal(outcome.goal?.id, quote.id);
assert(hasExtraActivity([outcome]));
assert(outcome.points[0].lines.some((l) => l.kind === "fork" && l.dashed && l.main));
assert.deepEqual(
  ids(graphChapters(drafts, true)[0]),
  drafts.map((c) => c.oid),
);
const replay = drafts.map((c) => ({ ...c }));
replay[3].rewrite = { from: "old", onto: "fork" };
replay[3].carries = ["old"];
replay.push(...replay.splice(1, 1));
const [amendedReplay] = graphChapters(replay);
assert.deepEqual(ids(amendedReplay), ["land", "local", "fork"]);
assert.equal(amendedReplay.points[1].rebasedDraft, "draft");
replay[2].checks = checks;
const [failedReplay] = graphChapters(replay);
assert(ids(failedReplay).includes("draft"));
assert(!failedReplay.points[1].rebasedDraft);
assert(!failedReplay.points[1].lines.some((line) => line.kind === "join"));
drafts[1].supersededBy = undefined;
assert.deepEqual(ids(graphChapters(drafts)[0]), ["land", "old", "local", "fork", "base"]);

const local = [
  commit("new", { rewrite: { from: "old" }, carries: ["old"] }),
  commit("old", { supersededBy: "new", checks }),
  base,
];
assert.deepEqual(graphChapters(local)[0].points[1].checks, [checks[1]]);
local[1].checks = [checks[0]];
assert.deepEqual(ids(graphChapters(local)[0]), ["new", "base"]);

const run = [
  commit("tip", { parent: "mid", quote }),
  commit("mid", { parent: "prior" }),
  commit("prior", { parent: "checkout", checks, quote: { id: "q", text: "Before" } }),
  commit("checkout"),
  commit("new", { parent: "fork", rewrite: { from: "old", onto: "fork" }, carries: ["old"] }),
  commit("fork", fork),
  commit("old", { checks }),
  base,
];
const compact = graphChapters(run, false, ["checkout"]);
const [work, rebased] = compact;
assert(hasExtraActivity(compact));
assert.deepEqual(ids(work), ["tip", "prior", "checkout", "base"]);
assert.deepEqual(work.points[0].omitted, ["mid"]);
assert(work.points[0].lines.some((l) => l.kind === "out" && l.compressed));
assert.equal(work.points[0].quote?.id, quote.id);
assert.equal(work.goal, undefined);
assert(!work.points[1].quote);
assert.deepEqual(work.points[1].checks, [checks[1]]);
assert.equal(rebased.points[2].before, "Before rebase");
assert(!rebased.lead.checks);
assert(rebased.points[0].lines.some((l) => l.kind === "fork" && l.dashed));
const full = graphChapters(run, true)[0];
assert.equal(full.points.length, run.length);
assert.equal(full.points[2].quote?.id, "q");
assert.deepEqual(full.points[2].checks, checks);

const original = commit("original", { checks, quote });
const tree = { anchor: original.oid, head: "tip", amendments: [commit("tip"), commit("draft")] };
const live = withAmendments([original, base], [tree]);
for (const all of [false, true]) {
  const [group] = graphChapters(live, all);
  const [tip] = group.points;
  assert.deepEqual(ids(group), ["tip", "base"]);
  assert(tip.c.amendments?.atTip);
  assert.deepEqual(
    tip.c.amendments.versions.map((c) => c.oid),
    ["tip", "draft", "original"],
  );
  assert(!tip.c.checks && !tip.c.quote && tip.source === original);
  assert.deepEqual(tip.checks, checks);
  assert.equal(tip.quote?.id, quote.id);
}
const [edit] = withAmendments([original, base], [{ ...tree, head: "follow-up" }]);
assert.equal(edit.amendments?.atTip, false);
const child = commit("child", { parent: original.oid });
const branched = withAmendments([child, original, base], [tree]);
assert(branched.includes(original) && branched[0].parent === original.oid);

const repo = { gitRoot: "/repo", problems: [other, landing, ...graphChapters(live)] };
const elsewhere = { gitRoot: "/elsewhere", problems: compact };
const repos = [elsewhere, repo];
const latest = { gitRoot: "/linked", graphRoot: repo.gitRoot, head: "ready" };
const focused = checkoutHistory(repos, latest, false);
assert.deepEqual(focused.current[0].problems, [landing]);
assert.deepEqual(
  focused.earlier[0].problems.map((g) => g.id),
  ["other", "tip"],
);
assert.equal(focused.earlier[1], elsewhere);
const amended = checkoutHistory(repos, { ...latest, ...tree, head: "follow-up" }, false);
assert.equal(amended.current[0].problems[0].id, "tip");
assert.deepEqual(checkoutHistory(repos, latest, true).current, [repo, elsewhere]);
assert.deepEqual(checkoutHistory(repos, { ...latest, head: "unknown" }, false).current, [
  repo,
  elsewhere,
]);
assert.deepEqual(checkoutHistory(repos, undefined, false).current, repos);

const followup = { ...latest, head: "unlinked-tip", tipAncestor: "land" };
assert.deepEqual(checkoutHistory(repos, followup, false).current[0].problems, [landing]);
assert(!landing.range.some((c) => c.oid === followup.head));
assert.deepEqual(checkoutHistory(repos, { ...followup, tipAncestor: "base" }, false).earlier, []);

const combined = commit("combined", {
  rewrite: { from: "fix", combined: true },
  carries: ["fix"],
  checks,
});
const [squash] = graphChapters(
  withAmendments([combined, commit("fix"), base], [{ ...tree, anchor: combined.oid }]),
);
assert.deepEqual(ids(squash), ["tip", "fix", "base"]);
assert.equal(squash.points[0].source, combined);
assert.equal(squash.points[1].before, "Combined into original combined");
assert(squash.points[0].lines.some((l) => l.kind === "fork" && l.dashed));

const copies = [commit("revision"), commit("copy", { copyOf: "revision" }), base];
assert.deepEqual(graphChapters(copies)[0].points[0].copies, [copies[1]]);
assert.deepEqual(ids(graphChapters(copies, true)[0]), ["revision", "copy", "base"]);
copies[1].checks = checks;
assert.deepEqual(ids(graphChapters(copies)[0]), ["revision", "copy", "base"]);

const named = commit("named", { subject: "revision", branch: "fix", copyOf: "revision" });
const [shared] = graphChapters([copies[0], named, base], false, ["named"]);
assert.deepEqual(ids(shared), ["revision", "named", "base"]);
assert(shared.points[1].mini && shared.points[1].branch === "fix");
