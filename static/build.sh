#!/usr/bin/env bash
# Builds what static.go embeds from dist/: the stylesheet, the WOFF2 fonts it
# names and their licences. Nix and `go generate` both run this, so the
# binary and the local loop cannot drift apart.
#
#   build.sh [OUT]   default: dist
#
# Needs tailwindcss (v4) and pyftsubset (fonttools with brotli) on PATH, and
# LEIDENQUIZ_FONTS pointing at <Family>.ttf and <Family>-OFL.txt files (the
# dev shell and package.nix set it). Run from static/.
set -euo pipefail

out=${1:-dist}
rm -rf "$out/fonts"
mkdir -p "$out/fonts"

tailwindcss --input input.css --output "$out/site.css" --minify

# Exactly the fonts input.css names, so the mapping lives in one place.
names=$(grep -o '/static/fonts/[A-Za-z0-9_-]*\.woff2' input.css | sed 's|.*/||; s|\.woff2$||' | sort -u)
for name in $names; do
  src=$LEIDENQUIZ_FONTS/$name.ttf
  [ -f "$src" ] || {
    echo "build.sh: input.css names $name, but $src does not exist" >&2
    exit 1
  }
  # Latin, as Google Fonts cuts it: the full fonts are four times larger.
  pyftsubset "$src" --output-file="$out/fonts/$name.woff2" --flavor=woff2 --layout-features='*' \
    --unicodes=U+0000-00FF,U+0131,U+0152-0153,U+02BB-02BC,U+02C6,U+02DA,U+02DC,U+0304,U+0308,U+0329,U+2000-206F,U+20AC,U+2122,U+2190-2193,U+2212,U+2215,U+FEFF,U+FFFD
done

# The OFL travels with the fonts.
cp "$LEIDENQUIZ_FONTS"/*-OFL.txt "$out/fonts/"
chmod u+w "$out"/fonts/*-OFL.txt
