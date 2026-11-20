#!/bin/sh
# The monthly job: bring the published passage indexes up to date and upload them.
#
#   scripts/publish-passages.sh OUT_DIR
#
# OUT_DIR mirrors the published dataset and is kept between runs (it holds
# last month's indexes, which this month's reuse). Stop it at any time and run
# it again; finished work is kept.
#
# Needs: ARK_RELEASE_KEY (the signing key file), ARK_EMBED_MODEL (the
# embedding model .gguf), ARK_LLAMA_SERVER (llama-server), and, to upload,
# the Hugging Face "hf" tool logged in with a write token and ARK_HF_DATASET
# (for example yourname/ark-passages). Without ARK_HF_DATASET nothing is
# uploaded. Optional: ARK_LIBRARY (folders that already hold archives,
# comma-separated) and ARK_PDFTEXT (the pdftext helper).
set -eu
OUT="${1:?usage: publish-passages.sh OUT_DIR}"
cd "$(dirname "$0")/.."
go build -o build/ark-publish ./cmd/ark
build/ark-publish passages publish -out "$OUT" -key "${ARK_RELEASE_KEY:?}" -model "${ARK_EMBED_MODEL:?}" \
  -llama "${ARK_LLAMA_SERVER:?}" ${ARK_PDFTEXT:+-pdftext "$ARK_PDFTEXT"} ${ARK_LIBRARY:+-library "$ARK_LIBRARY"}
if [ -n "${ARK_HF_DATASET:-}" ]; then
  # Uploads what changed, and removes from the dataset the index files this run dropped.
  hf upload "$ARK_HF_DATASET" "$OUT" . --repo-type dataset --delete "sidecars/*.parquet" --commit-message "Passage indexes $(date +%Y-%m)"
fi
