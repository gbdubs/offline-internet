"use strict";

const $ = id => document.getElementById(id);
const sessions = new Map();
let type, n, game;

function button(label, action) {
  const el = document.createElement("button");
  el.textContent = label;
  el.onclick = action;
  return el;
}

// Small sample positions for the collection page.
const samples = {
  sudoku: [4, "1  4 41  14 4  1"],
  crossword: [5, "##S##MATE###A###ART###S##"],
  search: [4, "WATERIVEDANLLEAD"],
  nonogram: [5, "0010001110111110111000100"],
  sum: [3, "328765149"],
  queens: [5, "0001001000000010010010000"],
  switches: [4, "1011010000101101"],
  binary: [4, "10 1 11001 01 01"],
  sliding: [3, "1235847 6"],
};
for (const [key, puzzle] of Object.entries({ ...tables, ...puzzles })) {
  const card = button("", () => openPuzzle(key, card.size || puzzle.initial || puzzle.sizes[0]));
  card.className = key;
  const sample = document.createElement("span");
  sample.className = "sample";
  sample.setAttribute("aria-hidden", "true");
  if (tables[key]) tableSample(sample, key);
  else {
    const [width, cells] = samples[key];
    sample.style.setProperty("--n", width);
    for (const [i, v] of [...cells].entries()) {
      const tile = document.createElement("span");
      tile.className = "tile";
      if (key === "crossword") {
        tile.textContent = v === "#" ? "" : v;
        tile.classList.toggle("wall", v === "#");
      } else if (key === "search" || key === "sudoku") {
        tile.textContent = v;
        tile.classList.toggle("on", key === "search" ? i % 5 === 0 : v !== " ");
      } else if (key === "queens") tile.textContent = v === "1" ? "♛" : "";
      else if (key === "nonogram" || key === "switches") tile.classList.toggle("on", v === "1");
      else {
        tile.textContent = v;
        tile.classList.toggle("on", key === "sum" ? [0, 2, 4, 5, 7].includes(i) : v !== " " && (key === "sliding" || v === "1"));
      }
      sample.append(tile);
    }
  }
  const name = document.createElement("strong");
  name.textContent = puzzle.name;
  const goal = document.createElement("span");
  goal.textContent = puzzle.goal;
  card.append(sample, name, goal);
  $("choices").append(card);
}

for (const [name, group] of [["All", null], ["Off the grid", tables], ["Grid puzzles", puzzles]]) {
  const filter = button(name, () => {
    for (const el of $("filters").children) el.setAttribute("aria-pressed", el === filter);
    for (const card of $("choices").children) card.hidden = !!group && !group[card.className];
  });
  filter.setAttribute("aria-pressed", !group);
  $("filters").append(filter);
}

function setupInput() {
  const keys = $("keys"), list = $("list");
  keys.replaceChildren();
  list.replaceChildren();
  keys.hidden = type !== "sudoku" && type !== "crossword";
  list.hidden = type !== "search" && type !== "crossword";
  $("prompt").hidden = type !== "crossword";
  if (!keys.hidden) {
    const rows = type === "sudoku" ? ["123456789".slice(0, n)] : ["QWERTYUIOP", "ASDFGHJKL", "ZXCVBNM"];
    for (const row of rows) {
      const strip = document.createElement("div");
      for (const key of row) strip.append(button(key, () => enter(key)));
      keys.append(strip);
    }
    keys.lastChild.append(button("Erase", () => enter("Backspace")));
  }
  if (type === "crossword") {
    game.entry = game.entries[0];
    game.active = game.entry.cells[0];
    for (const step of [1, n]) {
      const heading = document.createElement("strong");
      heading.textContent = step === 1 ? "Across" : "Down";
      list.append(heading);
      for (const entry of game.entries.filter(e => e.step === step)) {
        const clue = button(entry.number + ". " + entry.clue + " (" + entry.word.length + ")", () => {
          game.entry = entry;
          select(entry.cells.find(i => !game.board[i]) ?? entry.cells[0]);
          $("surface").scrollIntoView({ block: "nearest" });
        });
        list.append(clue);
      }
    }
  } else if (type === "sudoku") {
    game.active = game.start.indexOf(0);
  } else if (type === "search") {
    game.active = null;
    const heading = document.createElement("strong");
    heading.textContent = game.theme;
    list.append(heading);
    for (const { word } of game.words) {
      const name = document.createElement("span");
      name.textContent = word;
      list.append(name);
    }
  }
}

function select(i, toggle = false) {
  if (type === "crossword") {
    const matches = game.entries.filter(e => e.cells.includes(i));
    if (!matches.includes(game.entry)) game.entry = matches[0];
    else if (toggle && i === game.active && matches.length > 1) game.entry = matches.find(e => e !== game.entry);
  }
  game.active = i;
  game.tiles[i].focus({ preventScroll: true });
  render();
}

function enter(key) {
  const next = game.board.slice();
  let i = game.active;
  const erase = key === "Backspace" || key === "Delete";
  if (type === "crossword") {
    const cells = game.entry.cells;
    if (key === "Backspace" && !next[i]) i = cells[cells.indexOf(i) - 1] ?? i;
    if (game.move(next, i, erase ? "" : key.toUpperCase())) update(next);
    if (!erase) i = cells[cells.indexOf(i) + 1] ?? i;
  } else if (game.move(next, i, erase ? 0 : Number(key))) {
    update(next);
  }
  select(i);
}

function renderInput() {
  const { board, entry, active } = game;
  if (type === "crossword") {
    $("prompt").textContent = entry.number + (entry.step === 1 ? " Across · " : " Down · ") + entry.clue;
    $("list").querySelectorAll("button").forEach((el, i) => {
      const clue = game.entries[i];
      el.classList.toggle("current", entry === clue);
      el.classList.toggle("complete", clue.cells.every(p => board[p] === game.solution[p]));
    });
  } else if (type === "search") {
    $("list").querySelectorAll("span").forEach((el, i) => el.classList.toggle("complete", !!board[i]));
  }
  game.tiles.forEach((tile, i) => {
    tile.classList.toggle("selected", active === i);
    if (type !== "search") tile.tabIndex = active === i ? 0 : -1;
    if (type === "sudoku") {
      tile.classList.toggle("related", game.peers[active].includes(i) || board[active] && board[active] === board[i]);
      tile.classList.toggle("conflict", board[i] && game.peers[i].some(p => board[i] === board[p]));
    }
    if (type === "crossword") tile.classList.toggle("related", entry.cells.includes(i));
  });
}

// A single tap starts a selection. A drag or a second tap finishes it.
function findWord(a, b) {
  if (a === null || a === b) {
    game.active = a === null ? b : null;
    render();
    return;
  }
  game.active = null;
  const next = game.board.slice();
  if (game.move(next, a, b)) update(next);
  else {
    render();
    if (!game.won(next)) $("status").textContent = "Try another word";
  }
}

let dragStart = null;
function pointerCell(event) {
  return game.tiles.indexOf(document.elementFromPoint(event.clientX, event.clientY));
}
$("board").onpointerdown = event => {
  if (type !== "search" || !event.isPrimary || event.button !== 0) return;
  const i = game.tiles.indexOf(event.target);
  if (i < 0) return;
  dragStart = i;
  $("board").setPointerCapture(event.pointerId);
};
$("board").onpointermove = event => {
  if (dragStart === null || !event.isPrimary) return;
  const end = pointerCell(event);
  const path = end < 0 ? [] : segment(n, dragStart, end);
  game.tiles.forEach((tile, i) => tile.classList.toggle("related", path.includes(i)));
};
$("board").onlostpointercapture = () => {
  if (dragStart === null) return;
  dragStart = null;
  game.tiles.forEach(tile => tile.classList.remove("related"));
};
$("board").onpointerup = event => {
  if (dragStart === null || !event.isPrimary) return;
  const end = pointerCell(event);
  if (end >= 0) findWord(dragStart === end ? game.active : dragStart, end);
};

function openPuzzle(key, size, fresh = false) {
  type = key;
  n = size;
  const puzzle = tables[type] || puzzles[type];
  const id = type + n;
  if (fresh || !sessions.has(id)) {
    const puzzleState = puzzle.make(n);
    sessions.set(id, { ...puzzleState, board: puzzleState.start.slice(), history: [] });
  }
  game = sessions.get(id);
  $("library").hidden = true;
  $("game").hidden = false;
  $("name").textContent = puzzle.name;
  $("rules").textContent = puzzle.rules;
  $("play").textContent = puzzle.play;
  $("given").hidden = !game.axes || !game.start.some(Boolean);
  $("hint").hidden = !game.hint && !game.axes && !["sudoku", "crossword", "search"].includes(type);
  $("game").className = key;
  $("new").hidden = type === "tower";
  $("sizes").replaceChildren(...(puzzle.sizes.length === 1 ? [] : puzzle.sizes).map(s => {
    const option = button(puzzle.unit ? s + " " + puzzle.unit : s + " × " + s, () => openPuzzle(key, s));
    option.setAttribute("aria-pressed", s === n);
    return option;
  }));
  $("table").hidden = !tables[type];
  $("board").hidden = !!tables[type];
  if (tables[type]) {
    for (const el of ["keys", "list", "prompt"]) $(el).hidden = true;
    renderTable();
    $("table").querySelector("input, button:enabled")?.focus({ preventScroll: true });
    window.scrollTo(0, 0);
    return;
  }
  setupInput();
  const board = $("board");
  board.className = key;
  board.setAttribute("aria-label", puzzle.name);
  board.style.setProperty("--n", n);
  board.replaceChildren();
  if (type === "sum" || type === "nonogram") {
    game.targets.forEach((value, i) => {
      const label = document.createElement("span");
      label.className = i < n ? "clue row" : "clue";
      label.style.gridArea = i < n ? (i + 2) + " / 1" : "1 / " + (i - n + 2);
      label.textContent = i < n ? value : String(value).replaceAll(" ", "\n");
      board.append(label);
    });
  }
  game.tiles = indices(n * n).map(i => {
    const tile = button("", event => {
      if (type === "search") {
        if (!event.detail) findWord(game.active, i);
        return;
      }
      if (type === "crossword" || type === "sudoku") return select(i, true);
      const next = game.board.slice();
      if (game.move(next, i)) update(next);
    });
    tile.className = "tile";
    if (type === "sudoku") {
      if (i % game.width === 0 && i % n) tile.classList.add("box-left");
      if (Math.floor(i / n) % game.height === 0 && i >= n) tile.classList.add("box-top");
    }
    if (type === "crossword") {
      const entry = game.entries.find(e => e.cells[0] === i);
      if (entry) tile.dataset.number = entry.number;
      tile.classList.toggle("wall", !game.solution[i]);
    }
    board.append(tile);
    return tile;
  });
  render();
  (game.tiles[game.active] || game.tiles.find(tile => !tile.disabled)).focus({ preventScroll: true });
  window.scrollTo(0, 0);
}

function update(next) {
  game.history.push(game.board);
  game.board = next;
  render();
}

function render() {
  if (tables[type]) return renderTable();
  const { board, start, tiles, history } = game;
  const solved = game.won(board);
  tiles.forEach((tile, i) => {
    const v = board[i];
    const fixed = (game.axes || type === "queens" || type === "sudoku") && start[i];
    let label = v === 1 ? "shaded" : v === -1 ? "crossed out" : "blank";
    let text = v === -1 ? "×" : "";
    let on = v === 1;
    let blocked = false;
    switch (type) {
      case "sudoku":
      case "crossword":
        text = v || "";
        label = (tile.dataset.number ? "clue " + tile.dataset.number + ", " : "") + (text || "blank");
        on = !!v && !fixed;
        break;
      case "search":
        text = game.letters[i];
        on = board.some(path => path?.includes(i));
        label = text + (on ? ", found" : "");
        break;
      case "sum":
        text = game.numbers[i];
        label = text + (on ? ", selected" : v === -1 ? ", crossed out" : "");
        break;
      case "queens":
        blocked = !v && board.some((q, p) => q && attacks(n, p, i));
        text = v ? "♛" : "";
        label = v ? "queen" : blocked ? "blocked" : "open";
        break;
      case "switches":
        label = on ? "light on" : "light off";
        break;
      case "binary":
        text = v ? +on : "";
        label = v ? text : "blank";
        break;
      case "sliding":
        text = v || "";
        label = v || "gap";
        on = !!v;
        break;
    }
    tile.textContent = text;
    tile.classList.toggle("on", on);
    tile.classList.toggle("off", v === -1);
    tile.classList.toggle("fixed", !!fixed);
    tile.classList.toggle("blocked", blocked);
    tile.disabled = !!fixed || (type === "crossword" && !game.solution[i]);
    tile.setAttribute("aria-label", `Row ${Math.floor(i / n) + 1}, column ${i % n + 1}, ${label}${fixed ? ", fixed" : ""}`);
  });
  document.querySelectorAll(".clue").forEach((el, i) => {
    const line = game.axes[i];
    const value = game.clue(line.map(p => board[p]), line);
    el.classList.toggle("met", value === game.targets[i]);
    el.classList.toggle("over", type === "sum" && value > game.targets[i]);
  });
  if (type === "crossword" || type === "sudoku" || type === "search") renderInput();
  let status = history.length + (history.length === 1 ? " move" : " moves");
  if (type === "search") status = game.active !== null && !solved ? "Select the other end" :
    board.filter(Boolean).length + " of " + board.length + " words";
  if (type === "sudoku") {
    const left = board.filter(v => !v).length;
    status = !left ? "Check the repeated digits" : left === 1 ? "1 square left" : left + " squares left";
  }
  if (type === "crossword") status = game.entries.filter(e => e.cells.every(i => board[i] === game.solution[i])).length + " of " + game.entries.length + " clues";
  if (type === "queens") status = board.filter(Boolean).length + " of " + n + " queens";
  if (type === "switches") {
    const lit = board.filter(Boolean).length;
    status = lit + (lit === 1 ? " light on" : " lights on");
  }
  $("status").textContent = solved ? "Solved!" : status;
  $("status").classList.toggle("solved", solved);
  $("undo").disabled = !history.length;
  $("restart").disabled = board.every((v, i) => v === start[i]);
  $("hint").disabled = solved;
}

$("board").onkeydown = event => {
  if (event.metaKey || event.ctrlKey || event.altKey) return;
  if ((type === "crossword" || type === "sudoku") &&
      (event.key === "Backspace" || event.key === "Delete" ||
       (type === "crossword" ? /^[a-z]$/i : /^[1-9]$/).test(event.key))) {
    event.preventDefault();
    enter(event.key);
    return;
  }
  const delta = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -n, ArrowDown: n }[event.key];
  if (!delta) return;
  event.preventDefault();
  let i = game.tiles.indexOf(event.target);
  while (neighbors(n, i).includes(i + delta)) {
    i += delta;
    if (!game.tiles[i].disabled) {
      if (type === "crossword" || type === "sudoku") select(i);
      else game.tiles[i].focus();
      break;
    }
  }
};
$("back").onclick = () => {
  $("game").hidden = true;
  $("library").hidden = false;
  const card = $("choices").querySelector("." + type);
  card.size = n;
  card.focus();
};
$("new").onclick = () => openPuzzle(type, n, true);
$("undo").onclick = () => {
  if (type === "search") game.active = null;
  game.board = game.history.pop();
  render();
};
$("restart").onclick = () => {
  if (type === "search") game.active = null;
  game.history = [];
  game.board = game.start.slice();
  render();
};
$("hint").onclick = () => {
  if (game.hint) {
    $("status").textContent = game.hint(game.board);
    return;
  }
  const next = game.board.slice();
  if (type === "search") {
    const i = next.indexOf(null);
    game.active = null;
    next[i] = game.words[i].cells;
    update(next);
    return;
  }
  if (type === "sudoku" || type === "crossword") {
    const i = next[game.active] !== game.solution[game.active] ? game.active :
      next.findIndex((v, p) => v !== game.solution[p]);
    next[i] = game.solution[i];
    update(next);
    select(i);
    return;
  }
  let i = next.findIndex((v, p) => v && v !== game.solution[p]);
  if (i < 0) i = next.findIndex((v, p) => !v && (type === "binary" || game.solution[p] === 1));
  next[i] = game.solution[i];
  update(next);
  game.tiles[i].focus();
  if (!game.won(next)) $("status").textContent = "Hint applied in row " + (Math.floor(i / n) + 1) + ", column " + (i % n + 1);
};
