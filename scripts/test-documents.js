// Offline UI logic checks. Run with node scripts/test-documents.js.
"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

const events = {};
const context = vm.createContext({ crypto: require("node:crypto").webcrypto, window: { addEventListener(type, fn) { events[type] = fn; } } });
context.esc = s => String(s ?? "").replaceAll("&","&amp;").replaceAll("<","&lt;").replaceAll(">","&gt;").replaceAll('"',"&quot;");
for (const name of ["grid", "writing", "documenteditor", "printing"]) {
  vm.runInContext(fs.readFileSync(__dirname + "/../web/" + name + ".js", "utf8"), context);
}
const { calculateGrid, gridRange, gridLetter, writingHTML, documentHTML, pdfPages, printSettings } = context;
const note = writingHTML("# Plan\n- **Water**\n- [Route](https://example.org)\n\n> <camp>\n~~~\n**raw**\n~~~");
assert.match(note, /^<h1>Plan<\/h1><ul><li .*<b .*?>Water<\/b>/);
assert.match(note, /<a href="https:\/\/example.org".*?>Route<\/a>/);
assert.match(note, /<blockquote>&lt;camp&gt;<\/blockquote>/);
assert.ok(note.includes('class="md-literal">**raw**</div>'));
assert.ok(!writingHTML("[test](javascript:alert) <img>").includes("<a "));
assert.ok(writingHTML("---\ntitle: **Example**\n---").includes("title: **Example**"));
assert.ok(documentHTML({kind:"note", name:"notes.txt", blocks:[{kind:"text", text:"# <Text>"}]},{}).includes("# &lt;Text&gt;"));
assert.equal(gridLetter(26), "AA");
assert.equal(gridLetter(127), "DX");
assert.equal(context.shiftGridFormula("=SUM(Z1:AA2)",2,1), "=SUM(AA3:AB4)");
for (const literal of ["A1", "=$A$1+B2", '=IF(A1,"B2","")', "=Costs!A1", "=LOG10(A1)"]) {
  assert.equal(context.shiftGridFormula(literal,1,1), literal);
}
const clipboard = [["Item","Qty",""], ["a\tb",'two "quotes"', "two\nlines"], [""]];
const parsed = context.parseGridClipboard(context.gridClipboard(clipboard).replaceAll("\n","\r\n"));
assert.deepEqual(JSON.parse(JSON.stringify(parsed)), clipboard);
assert.equal(context.parseGridClipboard("1\t2\r\n3\t4\r\n").length, 2);
context.navigator = {platform:"MacIntel"};
assert.equal(context.editorKeys("Mod+S / Mod+Shift+S"), "Command+S / Command+Shift+S");
context.navigator.platform = "Linux";
assert.equal(context.editorKeys("Mod+Shift+Enter"), "Ctrl+Shift+Enter");

// File commands must leave other screens, dialogs and already handled keys alone.
function checkEditorKeys() {
  const clicks = [];
  const editor = { contains: () => true };
  const target = { closest: () => ({editorCommand: key => key === "b"}) };
  const elements = {
    "#main.document-editor":editor,
    "[data-print]":{click: () => clicks.push("print")},
    "[data-copy], [data-text-copy]":{click: () => clicks.push("copy")},
  };
  Object.assign(context,{main:editor, document:{activeElement:target}, $:s => elements[s]});
  function press(key, mods) {
    let handled = false;
    events.keydown({key, target, ...mods, preventDefault() { handled = true; }});
    return handled;
  }
  assert.ok(press("P",{metaKey:true}));
  assert.ok(press("s",{ctrlKey:true,shiftKey:true}));
  assert.ok(context.window.arkEditorCommand("b"));
  assert.ok(!press("p",{}));
  assert.ok(!press("p",{ctrlKey:true,defaultPrevented:true}));
  elements["#modal-root .modal"] = {};
  assert.ok(!press("s",{metaKey:true,shiftKey:true}));
  assert.ok(!context.window.arkEditorCommand("b"));
  delete elements["#modal-root .modal"];
  delete elements["#main.document-editor"];
  assert.ok(!press("p",{metaKey:true}));
  assert.deepEqual(clicks,["print","copy"]);
}
checkEditorKeys();

function checkWritingHistory() {
  const written = [];
  const area = {
    value:"old\n", selectionStart:0, selectionEnd:4,
    setSelectionRange(start,end) { this.selectionStart=start; this.selectionEnd=end; },
    setRangeText(text,start,end) {
      this.value = this.value.slice(0,start) + text + this.value.slice(end);
      this.setSelectionRange(start+text.length,start+text.length);
    }
  };
  const history = context.writingHistory(area,text => written.push(text));
  for (const ch of "new") {
    const e = {inputType:"insertText",timeStamp:written.length*100};
    area.onbeforeinput(e);
    area.setRangeText(ch,area.selectionStart,area.selectionEnd);
    area.oninput(e);
  }
  area.setSelectionRange(0,3);
  history.insert("**new**");
  history.undo();
  assert.equal(area.value,"new");
  assert.equal(area.selectionEnd,3);
  history.undo();
  assert.equal(area.value,"old\n");
  history.redo();
  history.redo();
  assert.equal(area.value,"**new**");
  assert.deepEqual(written.slice(-4),["new","old\n","new","**new**"]);
}
checkWritingHistory();
const ragged = [["=SUM(AA1:AA2)"], [...Array(26).fill(""), "8"]];
assert.equal(calculateGrid(ragged)[0][0], "8");
assert.equal(ragged[0].length, 1);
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
  // Keep the status text node intact so Chrome groups consecutive typing.
  const label = {nodeType:3, data:"Saved"};
  const status = {childNodes:[label], firstChild:label};
  let finish;
  Object.assign(context, {
    setTimeout, clearTimeout, Node:{TEXT_NODE:3}, $: s => s === "#record-status" ? status : null, toast() {},
    profileLocal: { setItem: (k,v) => drafts.set(k,v), removeItem: k => drafts.delete(k) },
    api: async (_, data) => {
      writes.push([Number(data.revision), data.name]);
      if (writes.length === 1) await new Promise(resolve => { finish = resolve; });
      if (writes.length === 3) throw Error("Disk full");
      return { revision: String(Number(data.revision) + 1), name:data.name };
    },
  });
  const desk = vm.runInContext("fileEditor", context);
  const data = {name:"Original", revision:"1"};
  desk.open(data);
  const rename = name => { data.name = name; desk.change(); };
  rename("First edit");
  const saving = desk.flush();
  rename("Second edit");
  assert.equal(label.data, "Saving…");
  const switching = desk.flush();
  assert.equal(writes.length, 1);
  finish();
  await Promise.all([saving, switching]);
  assert.equal(label.data, "Saved");
  assert.deepEqual(writes, [[1, "First edit"], [2, "Second edit"]]);
  assert.equal(drafts.size, 0);

  context.$ = () => null;
  rename("Keep this draft");
  await assert.rejects(desk.flush(), /Disk full/);
  assert.equal(JSON.parse([...drafts.values()][0]).name, "Keep this draft");
  await desk.flush();
  assert.deepEqual(writes.slice(2), [[3, "Keep this draft"], [3, "Keep this draft"]]);
  assert.equal(drafts.size, 0);
}
checkAutosave().catch(e => { console.error(e); process.exitCode = 1; });

async function checkPlanMigration() {
  const storage = new Map([["ark.coverage.plans", "{"], ["ark.plan", '{"zone":4}']]);
  const moved = [];
  const browser = vm.createContext({
    window: { addEventListener() {} },
    profileLocal: { getItem: k => storage.get(k), setItem: (k,v) => storage.set(k,v) },
    api: async (_, plan) => {
      if (!plan.data) throw Error("Missing plan");
      moved.push(plan.name);
    },
  });
  vm.runInContext(fs.readFileSync(__dirname + "/../web/documents.js", "utf8"), browser);
  await assert.rejects(browser.migratePlans(), /will retry/);
  assert.deepEqual(moved, ["My garden.planting.json"]);
  storage.set("ark.coverage.plans", '{"Broken":null,"Trip":{}}');
  await assert.rejects(browser.migratePlans(), /Missing plan/);
  assert.ok(moved.includes("Trip.coverage.json"));
  assert.ok(!storage.has("ark.plansMoved"));
  storage.set("ark.coverage.plans", '{"Trip":{}}');
  await browser.migratePlans();
  const count = moved.length;
  await browser.migratePlans();
  assert.equal(moved.length, count);
  assert.equal(storage.get("ark.plan"), '{"zone":4}');
}
checkPlanMigration().catch(e => { console.error(e); process.exitCode = 1; });
