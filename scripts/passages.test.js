const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");

function setup() {
  const app = fs.readFileSync("web/app.js", "utf8");
  const ui = vm.createContext({
    currentRoute: "", incognito: false, statusChange: 0,
    state: { status: { passagePrompt: "start", mode: { state: "floating" } } },
    $$: () => [], drawNotices() {}, toast() {},
  });
  vm.runInContext(app.slice(app.indexOf("function passageReminder()"), app.indexOf("const fileCheck =")), ui);
  return ui;
}

test("the reminder explains indexing and only appears on relevant screens", () => {
  const ui = setup();
  assert.match(ui.passageReminder(), /Start indexing/);
  assert.match(ui.passageReminder(), /external drive/);
  assert.match(ui.passageReminder(), /graphics processor/);
  ui.state.status = { passagePrompt: "resume" };
  ui.currentRoute = "library";
  assert.match(ui.passageReminder(), /Resume indexing/);
  assert.doesNotMatch(ui.passageReminder(), /external drive/);
  ui.currentRoute = "read";
  assert.equal(ui.passageReminder(), "");
  ui.currentRoute = "";
  ui.incognito = true;
  assert.equal(ui.passageReminder(), "");
  ui.incognito = false;
  ui.state.status.passagePrompt = "";
  assert.equal(ui.passageReminder(), "");
});

test("only the start button enables indexing, and a failed change can be retried", async () => {
  for (const choice of ["start", "day", "week", "never"]) {
    const ui = setup(), buttons = [{}];
    ui.$$ = () => buttons;
    assert.ok(ui.passageReminder().includes('data-passage="' + choice + '"'));
    ui.api = async () => { throw Error("Drive disconnected"); };
    await ui.answerPassageReminder(choice);
    assert.equal(buttons[0].disabled, false);
    assert.ok(ui.passageReminder());
    let sent;
    ui.api = async (path, body) => { sent = [path, JSON.parse(JSON.stringify(body))]; };
    await ui.answerPassageReminder(choice);
    assert.deepEqual(sent, ["/api/passages/settings", choice === "start" ? { paused: false } : { remind: choice }]);
    assert.equal(ui.passageReminder(), "");
  }
});
