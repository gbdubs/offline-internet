---
name: ark-add-a-guide
description: Add or edit a guided learning path in Ark's Learn section.
---

# Add a guide

Guides live in `catalog/guides.json`. Copy an existing guide's shape.

- Each guide has `id`, `icon`, `title`, `summary`, `time`, `safety` and `stages`.
- Each stage needs `title`, `goal`, `learn`, `read`, `do` and `ready`.
- Each `read` entry lists catalog item ids in `items`, plus `q` to search or `doc`
  for a PDF title. At least one entry per stage must be in the Pocket preset.
- `icon` must exist in `web/icons.svg`.
- Add the new id to `TestGuidesPointAtRealContent` in `catalog/catalog_test.go`.
- For health or safety facts, use authoritative sources and say what is uncertain.
- Run `sh scripts/check.sh`.
