#!/bin/sh
# Checks a copy of Ark. Works offline with the tools the Workshop provides.
set -u
cd "$(dirname "$0")/.."
failed=0
step() { printf '\n== %s\n' "$1"; shift; "$@" || failed=1; }
js_check() {
  for f in web/*.js catalog/puzzles/*.js; do
    if command -v node >/dev/null 2>&1; then node --check "$f" || return 1
    elif [ -n "${ARK_JS_CHECK:-}" ]; then "$ARK_JS_CHECK" "$f" || return 1
    fi
  done
}
fmt_check() { out=$(gofmt -l catalog cmd internal web); [ -z "$out" ] || { echo "Run gofmt on: $out"; return 1; }; }
step "JavaScript syntax" js_check
if command -v python3 >/dev/null 2>&1; then step "Release safeguards" python3 -B scripts/test-release.py; fi
if command -v python3 >/dev/null 2>&1; then step "Puzzle archive" python3 -B scripts/pack-puzzles.py; fi
if command -v node >/dev/null 2>&1; then step "Document editor" node scripts/test-documents.js; fi
if command -v node >/dev/null 2>&1; then step "Map navigation" node scripts/navigation-test.cjs; fi
if command -v node >/dev/null 2>&1; then step "Map modes" node scripts/map-modes-test.cjs; fi
if command -v node >/dev/null 2>&1 && node -e 'process.exit(Number(process.versions.node.split(".")[0]) >= 18 ? 0 : 1)'; then
  step "Ark Puzzles" node --test scripts/puzzles.test.js
  step "Ark addresses" node --test scripts/address.test.js
  step "Interface annotations" node --test scripts/annotations.test.js
  step "Live search" node --test scripts/search.test.js
  step "Passage reminders" node --test scripts/passages.test.js
  step "Content presets" node --test scripts/presets.test.js
  step "Read aloud" node --test scripts/speech.test.js
  step "Translation preferences" node --test scripts/translate.test.js
  step "Profiles" node --test scripts/profiles.test.js
  step "Home tiles" node --test scripts/hometiles.test.js
  step "Rotating examples" node --test scripts/ideas.test.js
  step "Calculator math" node --test scripts/calculators.test.js
  step "Parts and materials" node --test scripts/parts.test.js
fi
step "Go formatting" fmt_check
step "Go vet" go vet ./...
step "Go tests" go test ./...
[ "$failed" = 0 ] && printf '\nAll checks passed.\n' || { printf '\nSome checks failed.\n'; exit 1; }
