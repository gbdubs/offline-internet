// Offline UI logic checks. Run with node scripts/test-manuals.js.
"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

const context = vm.createContext({ crypto: require("node:crypto").webcrypto, window: { addEventListener() {} } });
for (const name of ["grid", "manuals", "printing"]) {
  vm.runInContext(fs.readFileSync(__dirname + "/../web/" + name + ".js", "utf8"), context);
}
const { calculateGrid, gridRange, pdfPages, printSettings } = context;
const rows = [
  ["Cost", "Count", "Total"],
  ["2", "3", "=A2 * B2"],
  ["5", "4", "=a3*b3"],
  ["=SUM(C2:C3)", "=(1+2)*-3", "=SUM(A2:B3,2,C2)"],
  ["=B5", "=SUM(A5:A5)", "=1/0"],
  ["=Z100", "=A1+1", "=globalThis.pwned=1"],
];
const values = calculateGrid(rows);
assert.equal(values[3].join(), "26,-9,22");
assert.equal(values[4].join(), "#CYCLE!,#CYCLE!,#DIV/0!");
assert.equal(values[5].join(), "#REF!,#VALUE!,#ERROR!");
assert.equal(context.pwned, undefined);
assert.equal(gridRange(rows, "b2:C4").right, 2);
assert.throws(() => gridRange(rows, "C2:B5"));
assert.throws(() => gridRange(rows, "A1:D1"));
assert.equal(pdfPages({ pages: 4 }, "2-3, 1").map(b => b.page).join(), "2,3,1");
for (const s of ["", "0", "2-1", "1-5", "-1", "1.2"]) assert.throws(() => pdfPages({ pages: 4 }, s));
assert.equal(printSettings({font:"url(example)", margin:-1}).font, "Georgia");

async function checkAutosave() {
  const writes = [], drafts = new Map();
  let finish;
  Object.assign(context, {
    setTimeout, clearTimeout, $: () => null, toast() {},
    profileLocal: { setItem: (k,v) => drafts.set(k,v), removeItem: k => drafts.delete(k) },
    api: async (_, data) => {
      if (!data) return { version: 1, records: [{ name: "Original" }] };
      writes.push([data.version, data.records[0].name]);
      if (writes.length === 1) await new Promise(resolve => { finish = resolve; });
      if (writes.length === 3) throw Error("Disk full");
      return { version: data.version + 1 };
    },
  });
  const desk = vm.runInContext("manualDesk", context);
  const data = await desk.load();
  const rename = name => { data.records[0].name = name; desk.change(); };
  rename("First edit");
  const saving = desk.flush();
  rename("Second edit");
  const switching = desk.flush();
  assert.equal(writes.length, 1);
  finish();
  await Promise.all([saving, switching]);
  assert.deepEqual(writes, [[1, "First edit"], [2, "Second edit"]]);
  assert.equal(drafts.size, 0);

  rename("Keep this draft");
  await assert.rejects(desk.flush(), /Disk full/);
  assert.equal(JSON.parse([...drafts.values()][0]).records[0].name, "Keep this draft");
  await desk.flush();
  assert.deepEqual(writes.slice(2), [[3, "Keep this draft"], [3, "Keep this draft"]]);
  assert.equal(drafts.size, 0);
}
checkAutosave().catch(e => { console.error(e); process.exitCode = 1; });
