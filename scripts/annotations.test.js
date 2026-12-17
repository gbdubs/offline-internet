const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");

const context = vm.createContext({
  CSS: { escape: s => s.replace(".", "\\.") }, crypto: { randomUUID: () => "test" },
  document: { documentElement: { dataset: { theme: "dark" } } },
  innerWidth: 800, innerHeight: 640, devicePixelRatio: 2,
  arkAddress: { format: route => "ark://" + route }, parseHash: () => "settings",
});
vm.runInContext(fs.readFileSync("web/annotations.js", "utf8"), context);
const { annotationRecord, annotationSelector, annotationMarkdown } = context;

test("selectors distinguish siblings and escape IDs", () => {
  const parent = { id: "a.b", children: [] };
  const child = name => ({ parentElement: parent, localName: name });
  parent.children = [child("span"), child("button"), child("button")];
  assert.equal(annotationSelector(parent.children[2]), "#a\\.b > button:nth-of-type(2)");
});

test("feedback keeps each selection's screen, frame position and styles after navigation", () => {
  const frame = { id: "frame", clientLeft: 1, clientTop: 1, getBoundingClientRect: () => ({ x: 19, y: 99 }) };
  const win = {
    frameElement: frame, getComputedStyle: () => ({ getPropertyValue: key => key === "font-size" ? "14px" : "" }),
    getSelection: () => ({ anchorNode: {}, focusNode: {}, toString: () => " selected words " }),
  };
  const el = {
    localName: "p", id: "intro", innerText: "First paragraph. ".repeat(30), ownerDocument: { defaultView: win },
    closest: () => null, getAttribute: () => null, contains: () => true, matches: () => false,
    getBoundingClientRect: () => ({ x: 5, y: 6, width: 80, height: 30 }),
  };
  const describe = (withContent, point, screen) => {
    assert.equal(withContent, false);
    return `Ark screen: ${screen}\nElement: #${point.el.id}`;
  };
  const first = annotationRecord({ el, x: 8, y: 10 }, describe);
  assert.equal(first.text.length, 240);
  win.frameElement = null;
  win.getSelection = () => null;
  context.parseHash = () => "about";
  el.id = "field";
  el.value = el.innerText = "private draft";
  el.matches = selector => selector.includes("textarea");
  const second = annotationRecord({ el, x: 9, y: 10 }, describe);
  const text = annotationMarkdown([{ ...first, note: "More space" }, { ...second, note: "Change the color" }]);
  const [, a, b] = text.split("## Annotation ");
  assert.match(a, /More space[\s\S]*ark:\/\/settings[\s\S]*#frame → #intro/);
  assert.match(a, /x=25, y=106, width=80, height=30 · Selected at \(28, 110\)/);
  assert.match(a, /800 × 640 @ 2x, dark theme/);
  assert.match(a, /Selected text: "selected words"/);
  assert.match(a, /font-size: 14px/);
  assert.match(b, /Change the color[\s\S]*ark:\/\/about[\s\S]*Selector: #field/);
  assert.doesNotMatch(b, /private draft|selected words|#frame/);
});
