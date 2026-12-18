"use strict";

// All moves produce a new position, or a message explaining an invalid move.
function tabletopGames(dictionary, clues, choose, shuffled) {
  const answers = Object.keys(clues).filter(w => dictionary.has(w));

  function web(goal) {
    // Positions 0..7 form a ring. Position 8 connects to every outer letter.
    function linked(a, b) {
      return a === 8 || b === 8 || Math.abs(a - b) === 1 || Math.abs(a - b) === 7;
    }
    const paths = new Map();
    let letters;
    function explore(path, word) {
      if (word.length >= 3 && dictionary.has(word)) paths.set(word, path);
      if (word.length === 6) return;
      letters.forEach((letter, i) => {
        if (!path.includes(i) && (!path.length || linked(path[path.length - 1], i))) {
          explore([...path, i], word + letter);
        }
      });
    }
    for (let attempt = 0; attempt < 12; attempt++) {
      // Plant a familiar six-letter word across two arcs and the hub.
      letters = shuffled([..."AEIOSTRNL"]);
      const seed = choose(answers.filter(w => w.length === 6));
      const offset = choose([0, 1, 2, 3, 4, 5, 6, 7]);
      [0, 1, 2, 8, 5, 6].forEach((p, i) => letters[p === 8 ? p : (p + offset) % 8] = seed[i]);
      paths.clear();
      explore([], "");
      if (paths.size >= goal + 5) break;
    }
    if (paths.size < goal) {
      letters = [..."TRAILSEND"];
      paths.clear();
      explore([], "");
    }
    return {
      start: [], letters, paths, linked, goal,
      move(board, path) {
        if (path.length < 3 || path.length > 6) return "Use three to six letters.";
        if (new Set(path).size !== path.length || path.some((p, i) => !letters[p] || i && !linked(path[i - 1], p))) {
          return "Use each circle once and follow the lines.";
        }
        const word = path.map(i => letters[i]).join("");
        if (!paths.has(word)) return "That word isn’t in the offline list.";
        if (board.includes(word)) return "You already found " + word + ".";
        return [...board, word];
      },
      hint(board) {
        const word = [...paths.keys()].filter(w => !board.includes(w)).sort((a, b) => b.length - a.length)[0];
        return "Try a " + word.length + "-letter word starting with " + word.slice(0, 2) + ".";
      },
      won: board => board.length >= goal,
    };
  }

  // Count exact matches first. Each remaining letter can only be used once.
  function feedback(answer, guess) {
    const remaining = [...answer];
    let exact = 0, misplaced = 0;
    for (const [i, letter] of [...guess].entries()) {
      if (letter === answer[i]) {
        exact++;
        remaining[i] = "";
      }
    }
    for (const [i, letter] of [...guess].entries()) {
      if (letter === answer[i]) continue;
      const p = remaining.indexOf(letter);
      if (p >= 0) {
        misplaced++;
        remaining[p] = "";
      }
    }
    return { exact, misplaced };
  }

  function checkWord(board, word, n) {
    if (word.length !== n) return "Enter a " + n + "-letter word.";
    if (!dictionary.has(word)) return "That word isn’t in the offline list.";
    if (board.includes(word)) return "You already used " + word + ".";
  }

  function hidden(n) {
    const answer = choose(answers.filter(w => w.length === n));
    return {
      start: [], answer, feedback,
      move: (board, word) => checkWord(board, word, n) || [...board, word],
      hint: () => clues[answer] + " · Starts with " + answer[0],
      won: board => board.includes(answer),
    };
  }

  // Pick connected endpoints with a familiar route. Any valid route counts.
  const ladders = [
    "CAT COT COG DOG", "SUN SIN SIT SAT SET", "MAN MAT BAT BAG BIG",
    "HEN PEN PAN PAT PET", "RED BED BAD BAG BUG", "ICE ACE APE APT ANT",
    "FOX BOX BOY BAY DAY", "TOP TAP CAP CAT CAR", "TEA SEA SEE BEE BED",
    "COLD CORD CARD WARD WARM", "HEAD HEAL TEAL TELL TALL TAIL",
    "FIRE FINE LINE LANE LAME LAMB", "DARK PARK PORK PORT POST COST",
    "BOOK COOK COOL COAL GOAL", "LOVE LIVE LINE LONE BONE",
    "EAST FAST FIST FISH WISH", "HIDE RIDE RISE ROSE NOSE",
    "SAND BAND BEND SEND SEED", "HATE HAVE HIVE LIVE LOVE",
    "STONE SHONE SHORE STORE STORY", "BREAD BREAK BLEAK BLEAT PLEAT PLEAD",
    "SHIRT SHORT SPORT SPOUT SCOUT", "PLANT PLANE PLACE PEACE PEACH",
    "BLACK BLANK BLINK CLINK CLICK CLOCK", "MOUSE HOUSE HORSE WORSE WORST",
    "TRAIN TRAIL GRAIL GRAIN BRAIN", "START STARE SHARE SHORE SCORE",
    "DREAM CREAM CREAK BREAK BREAD", "SLICE SLIDE GLIDE GUIDE GUISE",
  ].map(line => line.split(" "));

  function apart(a, b) {
    return [...a].filter((v, i) => v !== b[i]).length;
  }

  function ladder(n) {
    const chain = choose(ladders.filter(words => words[0].length === n)).slice();
    if (Math.random() < .5) chain.reverse();
    const target = chain[chain.length - 1];
    return {
      start: [chain[0]], target, chain,
      move(board, word) {
        const error = checkWord(board, word, n);
        if (error) return error;
        if (apart(board[board.length - 1], word) !== 1) return "Change exactly one letter.";
        return [...board, word];
      },
      hint(board) {
        const current = board[board.length - 1];
        const next = chain.slice().reverse().find(w => !board.includes(w) && apart(w, current) === 1);
        return next ? "Try " + next + " next." : "Undo to rejoin this route · " + chain.join(" → ");
      },
      won: board => board[board.length - 1] === target,
    };
  }

  const operators = {
    "+": (a, b) => a + b, "−": (a, b) => a - b,
    "×": (a, b) => a * b, "÷": (a, b) => a / b,
  };
  function combine(board, a, op, b) {
    if (a === b || !board[a] || !board[b]) return "Choose two different cards.";
    const value = operators[op](board[a], board[b]);
    if (!Number.isInteger(value) || value <= 0) return "The result must be a positive whole number.";
    return [...board.filter((_, i) => i !== a && i !== b), value];
  }
  function solve24(board) {
    if (board.length === 1) return board[0] === 24 ? [] : null;
    for (const a of board.keys()) for (const b of board.keys()) {
      if (a === b) continue;
      for (const op of Object.keys(operators)) {
        const next = combine(board, a, op, b);
        if (typeof next === "string") continue;
        const rest = solve24(next);
        if (rest) return [[a, op, b], ...rest];
      }
    }
    return null;
  }
  function make24() {
    let start = [3, 4, 5, 6];
    for (let attempt = 0; attempt < 20; attempt++) {
      const deal = Array.from({ length: 4 }, () => 1 + Math.floor(Math.random() * 9));
      if (solve24(deal)) {
        start = deal;
        break;
      }
    }
    return {
      start, move: combine, solve: solve24, ops: Object.keys(operators),
      hint(board) {
        const moves = solve24(board);
        if (!moves) return "This position can’t reach 24. Undo a move.";
        const [a, op, b] = moves[0];
        return "Try " + board[a] + " " + op + " " + board[b] + ".";
      },
      won: board => board.length === 1 && board[0] === 24,
    };
  }

  // Breadth-first search gives a shortest route from the current position,
  // even after a detour. The largest tower has just 3^5 positions.
  function route(board, goal, moves) {
    const seen = new Set([board.join()]);
    const queue = [{ board, path: [] }];
    for (const item of queue) {
      if (goal(item.board)) return item.path;
      for (const [label, next] of moves(item.board)) {
        if (seen.has(next.join())) continue;
        seen.add(next.join());
        queue.push({ board: next, path: [...item.path, label] });
      }
    }
  }
  function jugs() {
    const capacity = choose([[3, 5], [4, 7], [5, 8], [5, 9], [4, 9], [7, 10], [3, 8]]);
    const goal = choose(Array.from({ length: capacity[1] - 1 }, (_, i) => i + 1)
      .filter(v => v !== capacity[0] && v !== capacity[1] - capacity[0]));
    const won = board => board.includes(goal);
    function moves(board) {
      const options = [];
      for (const i of [0, 1]) {
        const name = i ? "B" : "A", other = 1 - i;
        if (board[i] < capacity[i]) options.push(["Fill " + name, board.map((v, p) => p === i ? capacity[i] : v)]);
        if (board[i]) options.push(["Empty " + name, board.map((v, p) => p === i ? 0 : v)]);
        const amount = Math.min(board[i], capacity[other] - board[other]);
        if (amount) options.push([i ? "B → A" : "A → B", board.map((v, p) => p === i ? v - amount : v + amount)]);
      }
      return options;
    }
    return {
      start: [0, 0], capacity, goal, moves, won,
      solve: board => route(board, won, moves),
      hint: board => "Next move · " + route(board, won, moves)[0],
    };
  }
  function tower(n) {
    // Each disk stores its peg, smallest disk first.
    const start = Array(n).fill(0);
    const won = board => board.every(p => p === 2);
    function moves(board) {
      const result = [];
      for (const from of [0, 1, 2]) for (const to of [0, 1, 2]) {
        const disk = board.indexOf(from), top = board.indexOf(to);
        if (from === to || disk < 0 || top >= 0 && top < disk) continue;
        const next = board.slice();
        next[disk] = to;
        result.push(["ABC"[from] + " → " + "ABC"[to], next]);
      }
      return result;
    }
    return {
      start, moves, won,
      solve: board => route(board, won, moves),
      hint: board => "Next move · " + route(board, won, moves)[0],
    };
  }

  return {
    web: {
      name: "Word Web", goal: "Link letters around a wheel.", sizes: [5, 8, 12], unit: "words", make: web,
      rules: "Follow the lines to spell different words of three to six letters. Use each circle once per word.",
      play: "Tap the last letter again to step back. Reach the word goal, then keep playing for extra words.",
    },
    hidden: {
      name: "Hidden Word", goal: "Deduce a word from two counts.", sizes: [4, 5, 6], initial: 5, unit: "letters", make: hidden,
      rules: "Guess the secret word. Exact counts letters in the right spot. Misplaced counts matching letters in other spots. Each letter counts once.",
      play: "Use as many guesses as you need. Hint gives a definition and the first letter.",
    },
    ladder: {
      name: "Word Ladder", goal: "Change one letter at a time.", sizes: [3, 4, 5], initial: 4, unit: "letters", make: ladder,
      rules: "Turn the first word into the target. Change one letter per step, keeping the others in place.",
      play: "Each step must be a new English word. Any route to the target counts.",
    },
    arithmetic: {
      name: "Make 24", goal: "Combine four cards to make 24.", sizes: [4], make: make24,
      rules: "Choose a card, an operation and a second card. The result becomes a new card. Finish with a single 24.",
      play: "Use positive whole numbers at every step. If you get stuck, undo or ask for a hint.",
    },
    jugs: {
      name: "Water Jugs", goal: "Measure an exact amount.", sizes: [2], make: jugs,
      rules: "Measure the target amount in either jug. Fill to the brim, empty completely or pour from one jug into the other.",
      play: "A pour stops when the first jug is empty or the other is full.",
    },
    tower: {
      name: "Tower of Hanoi", goal: "Move the stack to the last peg.", sizes: [3, 4, 5], unit: "disks", make: tower,
      rules: "Move the whole stack from A to C. Choose a peg to lift the top disk, then choose where to put it.",
      play: "Never place a larger disk on a smaller one. Tap the same peg to cancel.",
    },
  };
}

if (typeof module !== "undefined") module.exports = tabletopGames;
