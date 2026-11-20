---
name: ark-search-index
description: Change Ark's name search, ranking, typo handling, filters or index format.
---

# Change search

The code is in `internal/findex/`: `text.go` (words), `query.go` (search syntax),
`search.go` (matching and ranking), `build.go` (reading archives), `shard.go` (file
format), `streets.go` (map names), `lang.go` (languages), and for the map screen,
`mapquery.go` (reading addresses) and `mapsearch.go` (finding and ranking places).

- Add a case to `findex_test.go` for the behavior you want before changing ranking.
- If the index file format or its contents change, raise `SchemaVersion` in
  `build.go`. Every index then rebuilds by itself.
- Keep long word lists bounded, and avoid loading whole archives into memory.
- Run `sh scripts/check.sh`.
