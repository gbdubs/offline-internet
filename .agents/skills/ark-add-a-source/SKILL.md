---
name: ark-add-a-source
description: Add a downloadable collection, document or model to Ark's catalog.
---

# Add a source

Sources live in `catalog/catalog.json`.

- A Kiwix archive names `kiwix` and optional `flavour`; it must exist in
  `catalog/kiwix-snapshot.json`.
- A file or model needs `name`, `size` and `sha256` for each source.
- Use an existing `category`. If a larger item contains a smaller one, list the
  smaller in `covers`.
- Add it to a preset only if it fits that preset's `budget`.
- Check the license and record it in `license`.
- Run `sh scripts/check.sh`.
