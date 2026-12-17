"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const { evaluateSheet } = require("../web/units.js");
const { pick } = require("../web/ideas.js");

test("rotation wraps without skipping, survives reopening and keeps lists independent", () => {
  const saved = new Map();
  const profileLocal = { getItem: k => saved.get(k), setItem: (k, v) => saved.set(k, v) };
  const load = () => vm.runInNewContext(fs.readFileSync(require.resolve("../web/ideas.js"), "utf8") + "\narkIdeas", { profileLocal });
  const list = ["a", "b", "c", "d", "e"];
  const first = load();
  assert.deepEqual(first.rotate("a", list, 2), ["a", "b"]);
  assert.deepEqual(first.rotate("b", list, 2), ["a", "b"]);
  assert.deepEqual(load().rotate("a", list, 2), ["c", "d"]);
  assert.deepEqual(first.rotate("a", list, 2), ["e", "a"]);
  profileLocal.setItem = () => { throw Error("storage full"); };
  assert.deepEqual(first.rotate("a", list, 2), ["b", "c"]);
  assert.deepEqual(first.rotate("a", list, 2), ["d", "e"]);
});

test("consecutive sets have fresh options and the full cycle has no duplicates", () => {
  for (const [name, size] of Object.entries({ask:5, page:5, file:5, photo:5, draft:5, revise:3, help:2, lesson:2, plan:2, topics:4, kiwix:3, along:3, code:1, formula:2, expression:1})) {
    const all = pick(name, Infinity).map(x => Array.isArray(x) ? x[0] : x);
    assert.ok(all.length >= Math.max(10, size * 2), name);
    assert.equal(new Set(all).size, all.length, name);
    assert.deepEqual([...pick(name, size), ...pick(name, size)].map(x => Array.isArray(x) ? x[0] : x), all.slice(0, size*2), name);
  }
});

test("all scratchpad examples run and print, and all formula hints calculate", () => {
  for (const snippet of pick("code", Infinity)) {
    const lines = [];
    vm.runInNewContext(snippet, { print: (...args) => lines.push(args) }, { timeout: 1000 });
    assert.ok(lines.length && lines.length <= 12, snippet);
  }
  const { calculateGrid } = vm.runInNewContext(fs.readFileSync(require.resolve("../web/grid.js"), "utf8") + "\n({calculateGrid})");
  for (const formula of pick("formula", Infinity)) {
    const cells = Array.from({ length: 5 }, () => ["2", "3", "4", "5"]);
    cells[4][3] = formula;
    assert.ok(Number.isFinite(+calculateGrid(cells)[4][3]), formula);
  }
  for (const expression of pick("expression", Infinity)) {
    assert.ok(evaluateSheet(expression).lines[0].values?.length, expression);
  }
});

test("sample searches have local catalog matches", () => {
  const snapshot = require("../catalog/kiwix-snapshot.json").entries.map(e => [e.t, e.s, e.n, e.g].join(" ").toLowerCase());
  for (const q of pick("kiwix", Infinity)) assert.ok(snapshot.some(entry => entry.includes(q.toLowerCase())), q);
  const { guides } = require("../catalog/guides.json");
  const index = guides.map(g => (g.title + " " + g.summary).toLowerCase());
  for (const q of pick("topics", Infinity)) assert.ok(index.some(entry => q.toLowerCase().split(" ").some(word => word.length > 3 && entry.includes(word))), q);
  assert.ok(pick("lesson", Infinity).length > 2 * Math.max(...guides.map(g => g.stages.length)));
});
