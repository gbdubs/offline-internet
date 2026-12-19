# Sourced by the build scripts: sets CACHE_ROOT, where downloads are kept.
# Each checkout has its own .cache. To share one cache between checkouts,
# for example on an external drive, set ARK_BUILD_CACHE:
#   export ARK_BUILD_CACHE=/Volumes/MYDRIVE/ark-build-cache
# If that drive isn't attached, the build falls back to .cache.
CACHE_ROOT=.cache
if [ -n "${ARK_BUILD_CACHE:-}" ]; then
  if [ -d "$(dirname "$ARK_BUILD_CACHE")" ] && mkdir -p "$ARK_BUILD_CACHE" 2>/dev/null && [ -w "$ARK_BUILD_CACHE" ]; then
    CACHE_ROOT=$ARK_BUILD_CACHE
  else
    echo "  Build cache $ARK_BUILD_CACHE isn't available; using .cache" >&2
  fi
fi
