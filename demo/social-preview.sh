#!/bin/sh
# Renders demo/social-preview.html with headless Chrome (or Chromium) into
# docs/assets/social-preview.png (1200x630, the Open Graph image of the site)
# and demo/social-preview-github.png (1280x640, for the repository's settings:
# Settings > General > Social preview).
set -eu
cd "$(dirname "$0")/.."
chrome=${CHROME:-}
for c in "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
  "/Applications/Chromium.app/Contents/MacOS/Chromium" google-chrome chromium chromium-browser; do
  [ -n "$chrome" ] && break
  if [ -x "$c" ] || command -v "$c" >/dev/null 2>&1; then chrome=$c; fi
done
[ -n "$chrome" ] || { echo "no Chrome or Chromium found; set CHROME" >&2; exit 1; }
profile=$(mktemp -d)
trap 'rm -rf "$profile"' EXIT
render() {
  "$chrome" --headless=new --disable-gpu --hide-scrollbars --force-device-scale-factor=1 \
    --user-data-dir="$profile" --no-first-run --no-default-browser-check \
    --allow-file-access-from-files --virtual-time-budget=3000 \
    --window-size="$1" --screenshot="$2" "file://$PWD/demo/social-preview.html" >/dev/null 2>&1
  echo "$2"
}
render 1200,630 docs/assets/social-preview.png
render 1280,640 demo/social-preview-github.png
