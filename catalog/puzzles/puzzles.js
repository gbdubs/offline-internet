"use strict";

const indices = n => Array.from({ length: n }, (_, i) => i);
const choose = list => list[Math.floor(Math.random() * list.length)];

function shuffled(list) {
  const result = list.slice();
  for (let i = list.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [result[i], result[j]] = [result[j], result[i]];
  }
  return result;
}

// Rows then columns. A marked square is 1, a crossed-out square is -1,
// and 0 means the player hasn't decided yet.
function lines(n) {
  const rows = indices(n).map(r => indices(n).map(c => r * n + c));
  return rows.concat(indices(n).map(c => rows.map(row => row[c])));
}

function runs(row) {
  const groups = [];
  row.forEach((v, i) => {
    if (v !== 1) return;
    if (row[i - 1] !== 1) groups.push(0);
    groups[groups.length - 1]++;
  });
  return groups.join(" ") || "0";
}

function balanced(row) {
  return row.reduce((sum, v) => sum + v, 0) === 0 &&
    !row.some((v, i) => v === row[i - 1] && v === row[i - 2]);
}

// Add a given only when row and column deductions stall. Every other
// square follows from the clues, even without guessing or backtracking.
function givens(solution, axes, candidates) {
  const start = solution.map(() => 0);
  const known = start.slice();
  let remaining = known.length;
  while (remaining) {
    const before = remaining;
    axes.forEach((line, k) => {
      const options = candidates[k].filter(row => line.every((p, i) => !known[p] || known[p] === row[i]));
      line.forEach((p, i) => {
        if (known[p] || !options.every(row => row[i] === solution[p])) return;
        known[p] = solution[p];
        remaining--;
      });
    });
    if (remaining === before) {
      const p = choose(indices(known.length).filter(i => !known[i]));
      start[p] = known[p] = solution[p];
      remaining--;
    }
  }
  return start;
}

// Build balanced rows, keeping only prefixes that can still be completed
// in every column. This avoids a predictable pattern of paired rows.
function binaryGrid(n, rows) {
  const prefixes = new Set();
  for (const row of rows) {
    for (let end = 1; end <= n; end++) prefixes.add(row.slice(0, end).join());
  }
  function extend(grid) {
    if (grid.length === n) return grid.flat();
    for (const row of shuffled(rows)) {
      const next = [...grid, row];
      if (!row.every((_, i) => prefixes.has(next.map(r => r[i]).join()))) continue;
      const result = extend(next);
      if (result) return result;
    }
  }
  return extend([]);
}

function logicGrid(n, type) {
  const axes = lines(n);
  const patterns = indices(2 ** n).map(mask => indices(n).map(i => mask & (1 << i) ? 1 : -1));
  const numbers = type === "sum" ? indices(n * n).map(() => 1 + Math.floor(Math.random() * 9)) : [];
  const solution = type === "binary" ? binaryGrid(n, patterns.filter(balanced)) :
    indices(n * n).map(() => Math.random() < 0.55 ? 1 : -1);
  if (solution.every(v => v === -1)) solution[0] = 1;

  function clue(row, line) {
    if (type === "binary") return balanced(row);
    if (type === "nonogram") return runs(row);
    return row.reduce((sum, v, i) => sum + (v === 1 ? numbers[line[i]] : 0), 0);
  }
  const targets = axes.map(line => clue(line.map(i => solution[i]), line));
  const options = axes.map((line, k) => patterns.filter(row => clue(row, line) === targets[k]));
  const start = givens(solution, axes, options);
  return {
    start, solution, numbers, axes, targets, clue,
    move(board, i) {
      if (start[i]) return false;
      board[i] = board[i] === 0 ? 1 : board[i] === 1 ? -1 : 0;
      return true;
    },
    won: board => solution.every((v, i) => v === board[i] || (type !== "binary" && v === -1 && !board[i])),
  };
}

function attacks(n, a, b) {
  const dx = Math.abs(a % n - b % n);
  const dy = Math.abs(Math.floor(a / n) - Math.floor(b / n));
  return !dx || !dy || dx === dy;
}

function queens(n) {
  const cols = indices(n);
  function place(placed) {
    if (placed.length === n) return placed;
    for (const c of shuffled(cols)) {
      const i = placed.length * n + c;
      if (placed.some(p => attacks(n, p, i))) continue;
      const result = place([...placed, i]);
      if (result) return result;
    }
  }
  const positions = place([]);
  const fixed = choose(positions);
  const start = indices(n * n).map(i => +(i === fixed));
  return {
    start, solution: start.map((_, i) => +positions.includes(i)),
    move(board, i) {
      if (i === fixed || board.some((v, p) => v && p !== i && attacks(n, p, i))) return false;
      board[i] = 1 - board[i];
      return true;
    },
    won: board => board.filter(Boolean).length === n,
  };
}

function neighbors(n, i) {
  const cells = [];
  if (i >= n) cells.push(i - n);
  if (i + n < n * n) cells.push(i + n);
  if (i % n) cells.push(i - 1);
  if (i % n < n - 1) cells.push(i + 1);
  return cells;
}

function switches(n) {
  function move(board, i) {
    for (const p of [i, ...neighbors(n, i)]) board[p] = 1 - board[p];
    return true;
  }
  const start = Array(n * n).fill(0);
  const presses = shuffled(indices(start.length)).slice(0, Math.floor(start.length / 2));
  for (const i of presses) move(start, i);
  if (!start.some(Boolean)) move(start, presses.pop());
  return { start, presses, move, won: board => !board.some(Boolean) };
}

function sliding(n) {
  const solution = indices(n * n).map(i => (i + 1) % (n * n));
  const start = solution.slice();
  function move(board, i) {
    const gap = board.indexOf(0);
    if (!neighbors(n, gap).includes(i)) return false;
    [board[gap], board[i]] = [board[i], 0];
    return true;
  }
  const won = board => board.every((v, i) => v === solution[i]);
  // Walk the gap without immediately undoing the preceding move.
  const path = [];
  for (let step = 0; step < n * n * 10 || won(start); step++) {
    const gap = start.indexOf(0);
    move(start, choose(neighbors(n, gap).filter(i => i !== path[path.length - 1])));
    path.push(gap);
  }
  return { start, solution, path, move, won };
}

// Keep a removal only if forced digits alone still complete the grid.
// This also proves uniqueness without having to search for a second answer.
function sudoku(n) {
  const height = n === 9 ? 3 : 2, width = n / height;
  const order = size => shuffled(indices(n / size)).flatMap(b => shuffled(indices(size)).map(i => b * size + i));
  const rows = order(height), cols = order(width), digits = shuffled(indices(n).map(i => i + 1));
  const solution = rows.flatMap(r => cols.map(c => digits[(r * width + Math.floor(r / height) + c) % n]));
  const groups = lines(n);
  for (let r = 0; r < n; r += height) {
    for (let c = 0; c < n; c += width) {
      groups.push(indices(n).map(i => (r + Math.floor(i / width)) * n + c + i % width));
    }
  }
  const peers = solution.map((_, i) => [...new Set(groups.filter(g => g.includes(i)).flat())].filter(p => p !== i));
  const start = solution.slice();
  function solvable() {
    const board = start.slice();
    let progress;
    do {
      progress = false;
      board.forEach((v, i) => {
        if (v) return;
        const used = new Set(peers[i].map(p => board[p]));
        if (digits.filter(d => !used.has(d)).length === 1) {
          board[i] = solution[i];
          progress = true;
        }
      });
    } while (progress);
    return !board.includes(0);
  }
  for (const i of shuffled(indices(n * n))) {
    start[i] = 0;
    if (!solvable()) start[i] = solution[i];
  }
  return {
    start, solution, peers, height, width,
    move(board, i, value) {
      if (start[i] || board[i] === value || !Number.isInteger(value) || value < 0 || value > n) return false;
      board[i] = value;
      return true;
    },
    won: board => solution.every((v, i) => v === board[i]),
  };
}

const wordLists = typeof module !== "undefined" ? require("./words.js") : themes;
const clues = Object.assign({}, ...Object.values(wordLists));

// A straight segment, including both endpoints. Reject row wraparound.
function segment(n, a, b) {
  const dx = b % n - a % n, dy = Math.floor(b / n) - Math.floor(a / n);
  if (dx && dy && Math.abs(dx) !== Math.abs(dy)) return [];
  const step = Math.sign(dx) + n * Math.sign(dy);
  return indices(Math.max(Math.abs(dx), Math.abs(dy)) + 1).map(i => a + step * i);
}

function wordSearch(n) {
  const theme = choose(Object.keys(wordLists));
  const letters = Array(n * n).fill("");
  const words = [];
  for (const word of shuffled(Object.keys(wordLists[theme]))) {
    const paths = [];
    for (const [dx, dy] of [[1, 0], [0, 1], [1, 1], [1, -1]]) {
      for (let r = 0; r < n; r++) {
        for (let c = 0; c < n; c++) {
          const x = c + dx * (word.length - 1), y = r + dy * (word.length - 1);
          if (x >= n || y < 0 || y >= n) continue;
          const path = segment(n, r * n + c, y * n + x);
          for (const cells of [path, path.slice().reverse()]) {
            if (cells.every((p, i) => !letters[p] || letters[p] === word[i])) paths.push(cells);
          }
        }
      }
    }
    if (!paths.length) continue;
    const cells = choose(paths);
    cells.forEach((p, i) => letters[p] = word[i]);
    words.push({ word, cells });
    if (words.length === n) break;
  }
  letters.forEach((v, i) => { if (!v) letters[i] = choose("ABCDEFGHIJKLMNOPQRSTUVWXYZ"); });
  // Record the path actually found, even if filler letters produced a second copy.
  return {
    theme, words, letters, start: words.map(() => null),
    move(board, a, b) {
      const path = segment(n, a, b);
      const text = path.map(p => letters[p]).join("");
      const reverse = [...text].reverse().join("");
      const i = words.findIndex(({ word }) => word === text || word === reverse);
      if (i < 0 || board[i]) return false;
      board[i] = path;
      return true;
    },
    won: board => board.every(Boolean),
  };
}

function crossword(n) {
  const pool = Object.keys(clues).filter(w => w.length <= n);
  // Attach words at matching letters. Leave a gap at each end and
  // along both sides so every run in the grid has exactly one clue.
  function build() {
    const grid = Array(n * n).fill("");
    const entries = [];
    const first = choose(pool.filter(w => w.length >= 6));
    function add(word, step, cells) {
      cells.forEach((p, i) => grid[p] = word[i]);
      entries.push({ word, step, cells, clue: clues[word] });
    }
    const step = choose([1, n]);
    const middle = Math.floor(n / 2);
    add(first, step, indices(first.length).map(i => middle * (n + 1) + step * (i - Math.floor(first.length / 2))));
    for (const word of shuffled(pool)) {
      if (word === first) continue;
      let best = 0, options = [];
      for (const entry of entries) {
        const step = entry.step === 1 ? n : 1;
        const along = p => step === 1 ? p % n : Math.floor(p / n);
        for (const p of entry.cells) {
          for (let j = 0; j < word.length; j++) {
            if (word[j] !== grid[p]) continue;
            const offset = along(p) - j, start = p - j * step;
            if (offset < 0 || offset + word.length > n) continue;
            if (offset && grid[start - step] || offset + word.length < n && grid[start + word.length * step]) continue;
            const cells = indices(word.length).map(i => start + step * i);
            let crosses = 0;
            const fits = cells.every((q, i) => {
              if (grid[q]) {
                crosses++;
                return grid[q] === word[i] && !entries.some(e => e.step === step && e.cells.includes(q));
              }
              return neighbors(n, q).every(v => Math.abs(q - v) === step || !grid[v]);
            });
            if (!fits || crosses < best) continue;
            if (crosses > best) options = [];
            best = crosses;
            options.push(cells);
          }
        }
      }
      if (options.length) {
        const cells = choose(options);
        add(word, cells[1] - cells[0], cells);
      }
    }
    return { grid, entries };
  }
  let best = build();
  for (let attempt = 1; attempt < 6; attempt++) {
    const candidate = build();
    if (candidate.entries.length > best.entries.length) best = candidate;
  }
  const { grid: solution, entries } = best;
  const starts = [...new Set(entries.map(e => e.cells[0]))].sort((a, b) => a - b);
  for (const e of entries) e.number = starts.indexOf(e.cells[0]) + 1;
  entries.sort((a, b) => a.step - b.step || a.number - b.number);
  return {
    solution, entries, start: solution.map(() => ""),
    move(board, i, letter) {
      if (!solution[i] || !/^[A-Z]?$/.test(letter) || board[i] === letter) return false;
      board[i] = letter;
      return true;
    },
    won: board => solution.every((v, i) => v === board[i]),
  };
}

const puzzles = {
  sudoku: {
    name: "Sudoku", sizes: [4, 6, 9], initial: 9, make: sudoku,
    goal: "Fill each box, row and column.",
    rules: "Use each digit once in every row, column and outlined box. Repeated digits turn red.",
    play: "Select a square, then type a digit or use the keypad. Erase clears your entry.",
  },
  crossword: {
    name: "Crosswords", sizes: [7, 9, 11], initial: 9, make: crossword,
    goal: "Solve the Across and Down clues.",
    rules: "Choose a clue or square and type the answer. Tap a crossing again to switch direction.",
    play: "",
  },
  search: {
    name: "Word Search", sizes: [8, 10, 12], initial: 10, make: wordSearch,
    goal: "Find the hidden words.",
    rules: "Look across, down and diagonally. Words can also run backwards.",
    play: "Drag along a word or select its first and last letters in either order.",
  },
  nonogram: {
    name: "Nonograms", sizes: [5, 7, 9], make: n => logicGrid(n, "nonogram"),
    goal: "Shade the grid using clues.",
    rules: "Each clue gives the lengths of shaded runs in order. Leave at least one gap between runs. A zero means the whole line is empty.",
    play: "Tap to shade, tap again to mark a gap, then tap to clear. You can leave gaps blank.",
  },
  sum: {
    name: "Sum Grid", sizes: [4, 5, 6], make: n => logicGrid(n, "sum"),
    goal: "Pick numbers to match the totals.",
    rules: "The numbers you select must add up to the total beside each row and above each column. Each selected number counts in both directions.",
    play: "Tap to select, tap again to cross out, then tap to clear. You can leave unused numbers blank.",
  },
  queens: {
    name: "Queens", sizes: [5, 7, 8], make: queens,
    goal: "Keep the queens apart.",
    rules: "Place one queen in every row and column. No two can share a diagonal. The first queen stays in place.",
    play: "Tap an open square to place a queen or tap your queen to remove it. Stripes show squares within reach.",
  },
  switches: {
    name: "Light Switches", sizes: [3, 4, 5], make: switches,
    goal: "Turn off all the lights.",
    rules: "Each switch flips its own light and the lights directly above, below, left and right. Diagonals stay the same.",
    play: "Tap any square, lit or dark. Pressing it twice cancels the effect. The order of your presses doesn’t matter.",
  },
  binary: {
    name: "Binary Balance", sizes: [4, 6, 8], make: n => logicGrid(n, "binary"),
    goal: "Balance the zeros and ones.",
    rules: "Fill every row and column with equal numbers of zeros and ones. Never put three identical digits in a row vertically or horizontally.",
    play: "Tap to enter a 1, tap again for 0, then tap to clear.",
  },
  sliding: {
    name: "Sliding Tiles", sizes: [3, 4, 5], make: sliding,
    goal: "Slide the tiles into numerical order.",
    rules: "Arrange the tiles from smallest to largest, reading left to right across each row. Leave the bottom right corner empty.",
    play: "Tap a tile next to the empty space to slide it into the gap. Tiles only move horizontally or vertically.",
  },
};

if (typeof module !== "undefined") module.exports = { puzzles, lines, runs, balanced, attacks, neighbors, segment, choose, shuffled };
