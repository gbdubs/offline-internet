"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const { puzzles, runs, balanced, neighbors, lines } = require("../catalog/puzzles/puzzles.js");

test("clues separate groups, reject triples and respect board edges", () => {
  assert.equal(runs([1, 1, -1, 1, -1, 1]), "2 1 1");
  assert.equal(runs([0, -1, 0]), "0");
  assert.ok(balanced([-1, 1, 1, -1]));
  assert.ok(!balanced([1, 1, 1, -1, -1, -1]));
  assert.ok(!balanced([1, 1, -1, 1]));
  assert.deepEqual(neighbors(3, 2).sort(), [1, 5]);
  assert.deepEqual(neighbors(3, 3).sort(), [0, 4, 6]);
});

// Solve from the visible clues alone. A square is forced if every
// remaining pattern for its row or column has the same value there.
function deduce(game, n) {
  const board = game.start.slice();
  const patterns = Array.from({ length: 2 ** n }, (_, k) =>
    Array.from(k.toString(2).padStart(n, "0"), bit => bit === "1" ? 1 : -1));
  const options = game.axes.map((line, k) => patterns.filter(row => game.clue(row, line) === game.targets[k]));
  while (board.includes(0)) {
    const before = board.slice();
    game.axes.forEach((line, k) => {
      const rows = options[k].filter(row => line.every((p, i) => !board[p] || row[i] === board[p]));
      assert.ok(rows.length);
      line.forEach((p, i) => {
        if (rows.every(row => row[i] === rows[0][i])) board[p] = rows[0][i];
      });
    });
    assert.notDeepEqual(board, before, "deductions stalled");
  }
  return board;
}

for (const [type, puzzle] of Object.entries(puzzles)) {
  if (["sudoku", "crossword", "search"].includes(type)) continue;
  test(puzzle.name + " starts unsolved and can be finished in each size", () => {
    for (const n of puzzle.sizes) {
      for (let trial = 0; trial < 12; trial++) {
        const game = puzzle.make(n);
        const board = game.start.slice();
        assert.equal(board.length, n * n);
        assert.ok(!game.won(board));
        if (game.axes) {
          const answer = deduce(game, n);
          assert.deepEqual(answer, game.solution);
          for (const [i, v] of answer.entries()) {
            if (board[i]) assert.ok(!game.move(board, i));
            else if (v === 1 || type === "binary") {
              assert.ok(game.move(board, i));
              if (v === -1) assert.ok(game.move(board, i));
            }
          }
        } else if (type === "queens") {
          const fixed = board.indexOf(1);
          assert.ok(!game.move(board, fixed));
          assert.ok(!game.move(board, (fixed + n) % board.length));
          game.solution.forEach((v, i) => {
            if (v && i !== fixed) assert.ok(game.move(board, i));
          });
        } else if (type === "switches") {
          for (const i of game.presses) assert.ok(game.move(board, i));
        } else {
          assert.ok(!game.move(board, board.indexOf(0)));
          for (const i of game.path.reverse()) assert.ok(game.move(board, i));
          assert.deepEqual(board, game.solution);
        }
        assert.ok(game.won(board));
        assert.ok(!game.won(game.start));
      }
    }
  });
}

const themes = require("../catalog/puzzles/words.js");
const clues = Object.assign({}, ...Object.values(themes));

// Count solutions independently of the generator, stopping at two.
function sudokuCount(board, n, height, width) {
  const digits = Array.from({ length: n }, (_, i) => i + 1);
  let best, choices;
  for (let i = 0; i < board.length; i++) {
    if (board[i]) continue;
    const row = Math.floor(i / n), col = i % n;
    const corner = (row - row % height) * n + col - col % width;
    const used = new Set();
    for (let k = 0; k < n; k++) {
      used.add(board[row * n + k]);
      used.add(board[col + k * n]);
      used.add(board[corner + Math.floor(k / width) * n + k % width]);
    }
    const available = digits.filter(v => !used.has(v));
    if (!choices || available.length < choices.length) {
      best = i;
      choices = available;
      if (choices.length <= 1) break;
    }
  }
  if (!choices) return 1;
  let count = 0;
  for (const value of choices) {
    board[best] = value;
    count += sudokuCount(board, n, height, width);
    board[best] = 0;
    if (count >= 2) break;
  }
  return count;
}

test("Sudoku has exactly one solution and protects the givens", () => {
  for (const n of puzzles.sudoku.sizes) {
    for (let trial = 0; trial < 12; trial++) {
      const g = puzzles.sudoku.make(n), board = g.start.slice();
      assert.ok(!g.won(board));
      assert.equal(sudokuCount(board, n, n === 9 ? 3 : 2, n === 4 ? 2 : 3), 1);
      for (const [i, digit] of g.solution.entries()) {
        assert.ok(digit >= 1 && digit <= n);
        assert.ok(!g.peers[i].some(j => g.solution[j] === digit));
        if (board[i]) assert.ok(!g.move(board, i, 0));
        else {
          assert.ok(!g.move(board, i, n + 1));
          assert.ok(g.move(board, i, digit));
        }
      }
      assert.ok(g.won(board));
    }
  }
});

test("every crossword run has a numbered clue, a crossing and a matching answer", () => {
  for (const n of puzzles.crossword.sizes) {
    for (let trial = 0; trial < 20; trial++) {
      const g = puzzles.crossword.make(n), board = g.start.slice();
      assert.ok(!g.won(board));
      const starts = [...new Set(g.entries.map(e => e.cells[0]))].sort((a, b) => a - b);
      const runs = [];
      for (const line of lines(n)) {
        let cells = [];
        for (const i of [...line, -1]) {
          if (g.solution[i]) cells.push(i);
          else {
            if (cells.length > 1) runs.push(cells.join());
            cells = [];
          }
        }
      }
      assert.deepEqual(g.entries.map(e => e.cells.join()).sort(), runs.sort());
      assert.equal(new Set(g.entries.map(e => e.word)).size, g.entries.length);
      for (const entry of g.entries) {
        assert.ok(entry.clue && entry.clue === clues[entry.word]);
        assert.equal(entry.number, starts.indexOf(entry.cells[0]) + 1);
        assert.ok(entry.cells.some(i => g.entries.some(e => e !== entry && e.cells.includes(i))));
        entry.cells.forEach((i, k) => {
          if (!board[i]) assert.ok(g.move(board, i, entry.word[k]));
          assert.equal(board[i], entry.word[k]);
        });
      }
      assert.ok(g.won(board));
      assert.ok(!g.move(board, g.solution.indexOf(""), "A"));
    }
  }
});

test("word searches accept both directions, count each word once and reject bent paths", () => {
  for (const n of puzzles.search.sizes) {
    for (let trial = 0; trial < 20; trial++) {
      const g = puzzles.search.make(n), board = g.start.slice();
      assert.ok(!g.won(board));
      assert.ok(!g.move(board, 0, n + 2));
      assert.ok(g.words.length >= 5);
      assert.match(g.letters.join(""), new RegExp("^[A-Z]{" + n * n + "}$"));
      for (const { word, cells } of g.words) {
        assert.ok(themes[g.theme][word]);
        assert.equal(cells.map(i => g.letters[i]).join(""), word);
        const a = cells[0], b = cells.at(-1);
        assert.ok(g.move(board, b, a));
        assert.ok(!g.move(board, a, b));
        assert.ok(g.move(g.start.slice(), a, b));
      }
      assert.ok(g.won(board));
    }
  }
});

const dictionary = require("../catalog/puzzles/enable.js");
const { choose, shuffled } = require("../catalog/puzzles/puzzles.js");
const tabletopGames = require("../catalog/puzzles/tabletop.js");
const tables = tabletopGames(dictionary, clues, choose, shuffled);

test("Word Web goals are reachable without reusing a circle or a word", () => {
  for (const goal of tables.web.sizes) {
    for (let trial = 0; trial < 15; trial++) {
      const g = tables.web.make(goal);
      let board = g.start;
      assert.equal(typeof g.move(board, [0, 1, 0]), "string");
      assert.equal(typeof g.move(board, [0, 3, 4]), "string");
      for (const [word, path] of g.paths) {
        assert.ok(g.hint(board));
        assert.ok(dictionary.has(word));
        board = g.move(board, path);
        assert.equal(board.at(-1), word);
        assert.equal(typeof g.move(board, path), "string");
        if (g.won(board)) break;
      }
      assert.equal(board.length, goal);
      assert.ok(g.won(board));
    }
  }
});

test("Hidden Word counts duplicates once, with exact matches first", () => {
  for (const n of tables.hidden.sizes) {
    const g = tables.hidden.make(n);
    assert.deepEqual(g.feedback("SHEEP", "PEEPS"), { exact: 1, misplaced: 3 });
    assert.deepEqual(g.feedback("WATER", "EERIE"), { exact: 0, misplaced: 2 });
    assert.deepEqual(g.feedback("LEVEL", "LEECH"), { exact: 2, misplaced: 1 });
    assert.ok(clues[g.answer]);
    assert.equal(typeof g.move([], "Z".repeat(n)), "string");
    assert.ok(g.won(g.move([], g.answer)));
  }
});

test("Word Ladder routes use real words and allow alternate paths", () => {
  const options = new Set();
  const all = tabletopGames(dictionary, clues, words => {
    for (const chain of words) options.add(chain);
    return words[0];
  }, shuffled);
  for (const n of all.ladder.sizes) all.ladder.make(n);
  for (const chain of options) {
    const g = tabletopGames(dictionary, clues, () => chain, shuffled).ladder.make(chain[0].length);
    assert.ok(dictionary.has(g.start[0]));
    let board = g.start;
    for (const word of g.chain.slice(1)) {
      assert.ok(g.hint(board));
      board = g.move(board, word);
      assert.ok(Array.isArray(board), word);
    }
    assert.ok(g.won(board));
    assert.equal(typeof g.move(board, g.target), "string");
    if (chain[0] === "CAT") {
      const route = ["CAT", "COT", "DOT", "DOG"];
      if (g.target === "CAT") route.reverse();
      assert.ok(g.won(route.slice(1).reduce(g.move, g.start)));
    }
  }
});

test("Make 24 provides a solution using only positive whole numbers", () => {
  for (let trial = 0; trial < 50; trial++) {
    const g = tables.arithmetic.make(4);
    let board = g.start;
    assert.equal(typeof g.move([3, 2], 0, "÷", 1), "string");
    assert.equal(typeof g.move([3, 2], 1, "−", 0), "string");
    assert.equal(typeof g.move(board, 0, "+", 0), "string");
    for (const step of g.solve(board)) {
      assert.ok(g.hint(board));
      board = g.move(board, ...step);
      assert.ok(board.every(v => Number.isInteger(v) && v > 0));
    }
    assert.deepEqual(board, [24]);
    assert.ok(g.won(board));
  }
});

test("Water Jugs and Tower of Hanoi hints lead to the goal after a detour", () => {
  for (const key of ["jugs", "tower"]) {
    for (const n of tables[key].sizes) {
      for (let trial = 0; trial < (key === "jugs" ? 40 : 1); trial++) {
        const g = tables[key].make(n);
        assert.ok(!g.won(g.start));
        if (key === "tower") {
          assert.equal(g.solve(g.start).length, 2 ** n - 1);
          assert.ok(!new Map(g.moves([1, 0, 0])).has("A → B"));
        }
        let board = choose(g.moves(g.start))[1];
        for (const step of g.solve(board)) {
          assert.ok(g.hint(board).endsWith(step));
          board = new Map(g.moves(board)).get(step);
          if (key === "jugs") assert.ok(board.every((v, i) => v >= 0 && v <= g.capacity[i]));
        }
        assert.ok(g.won(board));
      }
    }
  }
});
