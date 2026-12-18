"use strict";

const tables = tabletopGames(lexicon, clues, choose, shuffled);

function element(tag, cls, text = "") {
  const el = document.createElement(tag);
  el.className = cls;
  el.textContent = text;
  return el;
}

function wheel(letters, action) {
  const ring = element("div", "wheel");
  letters.forEach((letter, i) => {
    const node = action ? button(letter, () => action(i)) : element("span", "", letter);
    const angle = i * Math.PI / 4;
    const radius = i === 8 ? 0 : 40;
    node.style.left = 50 + radius * Math.sin(angle) + "%";
    node.style.top = 50 - radius * Math.cos(angle) + "%";
    if (i !== 8) {
      const line = element("i", "edge");
      line.style.transform = "rotate(" + i * 45 + "deg)";
      ring.append(line);
    }
    ring.append(node);
  });
  return ring;
}

function jug(water, capacity) {
  const cup = element("span", "jug");
  const fill = element("span", "water");
  fill.style.height = water / capacity * 100 + "%";
  cup.append(fill, element("span", "level", water + " / " + capacity));
  return cup;
}

function peg(el, board, p) {
  el.className = "peg";
  board.forEach((position, i) => {
    if (position !== p) return;
    const disk = element("span", "disk");
    disk.style.width = 30 + 66 * (i + 1) / board.length + "%";
    disk.style.background = ["#d3893a", "#b75549", "#297b78", "#505b97", "#734684"][i];
    el.append(disk);
  });
  return el;
}

function tableSample(sample, key) {
  sample.classList.add("illustration");
  if (key === "web") sample.append(wheel([..."TRAILSEND"]));
  if (key === "hidden") sample.append(element("span", "", "R I V E R"), element("b", "", "?"));
  if (key === "ladder") {
    for (const word of ["COLD", "CORD", "CARD"]) sample.append(element("span", "", word));
  }
  if (key === "arithmetic") {
    for (const digit of [3, 8, 4]) sample.append(element("span", "", digit));
  }
  if (key === "jugs") sample.append(jug(2, 3), jug(4, 5));
  if (key === "tower") {
    for (const p of [0, 1, 2]) sample.append(peg(element("span", ""), [1, 0, 0], p));
  }
}

function renderTable() {
  const panel = $("table"), board = game.board;
  const won = game.won(board);
  const message = $("status");
  const count = game.history.length;
  message.classList.toggle("solved", won);
  message.textContent = won ? "Solved in " + count + (count === 1 ? " move!" : " moves!") :
    count + (count === 1 ? " move" : " moves");
  $("hint").disabled = won;
  $("undo").disabled = $("restart").disabled = !count;
  panel.replaceChildren();

  function commit(next) {
    if (typeof next === "string") message.textContent = next;
    else update(next);
  }
  if (type === "web") {
    const path = [];
    const draft = element("div", "draft");
    const ring = wheel(game.letters, i => {
      if (path[path.length - 1] === i) path.pop();
      else if (path.includes(i)) return;
      else if (path.length && !game.linked(path[path.length - 1], i)) {
        message.textContent = "Choose a connected letter.";
        return;
      } else if (path.length < 6) path.push(i);
      showPath();
    });
    function showPath() {
      ring.querySelectorAll("button").forEach((node, i) => {
        node.setAttribute("aria-pressed", path.includes(i));
        node.classList.toggle("last", path[path.length - 1] === i);
      });
      draft.textContent = path.map(i => game.letters[i]).join("") || "Choose a letter";
      message.textContent = (won ? "Goal reached! " : "") + board.length + " of " + game.goal + " words";
    }
    const controls = element("div", "row");
    controls.append(button("Clear", () => { path.length = 0; showPath(); }),
      button("Add word", () => commit(game.move(board, path))));
    panel.append(draft, ring, controls, element("p", "trail", board.join(" · ")));
    showPath();
  } else if (type === "hidden" || type === "ladder") {
    const hidden = type === "hidden";
    panel.append(element("div", "objective", hidden ? (won ? game.answer : "? ".repeat(n).trim()) :
      board[board.length - 1] + " → " + game.target));
    if (!won) {
      const row = element("div", "row");
      const input = element("input", "guess");
      input.setAttribute("aria-label", "Enter a " + n + "-letter word");
      input.placeholder = n + " letters";
      input.autocomplete = "off";
      input.spellcheck = false;
      input.maxLength = n;
      function submit() {
        const next = game.move(board, input.value.trim().toUpperCase());
        commit(next);
        if (typeof next === "string") input.select();
        else panel.querySelector("input")?.focus({ preventScroll: true });
      }
      input.onkeydown = event => {
        if (event.key === "Enter" && !event.isComposing) submit();
      };
      row.append(input, button(hidden ? "Guess" : "Add step", submit));
      panel.append(row);
    }
    if (hidden) {
      if (board.length) {
        const list = element("div", "feedback");
        for (const label of ["Guess", "Exact", "Misplaced"]) list.append(element("small", "", label));
        for (const word of board.slice().reverse()) {
          const result = game.feedback(game.answer, word);
          for (const v of [word, result.exact, result.misplaced]) list.append(element("span", "", v));
        }
        panel.append(list);
      }
    } else panel.append(element("p", "trail", board.join(" → ")));
  } else if (type === "arithmetic") {
    const cards = element("div", "row cards");
    const ops = element("div", "row ops");
    let first, operation;
    function highlight() {
      [...cards.children].forEach((el, i) => el.setAttribute("aria-pressed", i === first));
      [...ops.children].forEach(el => {
        el.disabled = first === undefined;
        el.setAttribute("aria-pressed", el.textContent === operation);
      });
    }
    board.forEach((v, i) => {
      const card = button(v, () => {
        if (first === i) first = operation = undefined;
        else if (!operation) first = i;
        else return commit(game.move(board, first, operation, i));
        highlight();
      });
      card.disabled = board.length === 1;
      cards.append(card);
    });
    for (const op of game.ops) ops.append(button(op, () => { operation = op; highlight(); }));
    highlight();
    panel.append(element("div", "objective", "Make 24"), cards, ops);
    if (!won && board.length === 1) message.textContent = "Undo to try a different operation.";
  } else if (type === "jugs") {
    const vessels = element("div", "vessels");
    const moves = new Map(game.moves(board));
    panel.append(element("div", "objective", "Measure " + game.goal + " L"), vessels);
    for (const i of [0, 1]) {
      const stack = element("div", "vessel");
      const cup = jug(board[i], game.capacity[i]);
      cup.style.height = 90 + 105 * game.capacity[i] / game.capacity[1] + "px";
      stack.append(cup);
      for (const label of ["Fill " + "AB"[i], "Empty " + "AB"[i], i ? "B → A" : "A → B"]) {
        const control = button(label, () => commit(moves.get(label)));
        control.disabled = won || !moves.has(label);
        stack.append(control);
      }
      vessels.append(stack);
    }
  } else if (type === "tower") {
    const pegs = element("div", "pegs");
    let from;
    for (const p of [0, 1, 2]) {
      const control = button("", () => {
        const name = "ABC"[p];
        if (from === undefined || from === name) {
          if (!board.includes(p)) return;
          from = from ? undefined : name;
          control.setAttribute("aria-pressed", !!from);
          return;
        }
        const next = new Map(game.moves(board)).get(from + " → " + name);
        commit(next || "A larger disk can’t sit on a smaller disk.");
      });
      control.disabled = won;
      const disks = board.flatMap((v, i) => v === p ? [i + 1] : []);
      control.setAttribute("aria-label", "Peg " + "ABC"[p] + (disks.length ? ", disks " + disks.join(", ") : ", empty"));
      control.dataset.peg = "ABC"[p];
      pegs.append(peg(control, board, p));
    }
    panel.append(element("div", "objective", "A → C"), pegs, element("small", "", "Minimum moves · " + (2 ** n - 1)));
  }
}
