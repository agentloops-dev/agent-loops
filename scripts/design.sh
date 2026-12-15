#!/bin/sh
# The design system (#4600; specs/4600-design-system/spec.md).
#
#   scripts/design.sh gen             write the CSS token files from design/tokens.json (#4602;
#                                     Nx's design:gen, #5628):
#                                     Web/src/theme/tokens.css, www/tokens.css,
#                                     docs/stylesheets/tokens.css, Go/internal/forgepages/tokens.css,
#                                     Go/internal/paperpage/tokens.css, deploy/site/www/oauth/tokens.css,
#                                     the token tables in docs/reference/design-system.md (#4604),
#                                     and its Components table from design/components.json (#8627);
#                                     DesignTokensTests checks Paper.swift, StateTint.swift,
#                                     TypeScale.swift and the AccentColor assets against the JSON
#   scripts/design.sh check           write nothing; fail when a token file or the Components table is
#                                     not what the JSON makes, or a component's file lacks its symbol (scripts/lint.sh runs it, so CI fails on a stale file)
#   scripts/design.sh selftest        scripts/design.py's own test
#   scripts/design.sh marks           copy the Dragon Rider marks and render the Blob artwork
#   scripts/design.sh marks --check   write nothing; fail when a mark is not what `marks` makes
#                                     (CI's `apps` job, #4615): the same bytes, or for a PNG the
#                                     same size and every channel within 8/255
#   scripts/design.sh icons           make the Lucide symbols (#4976): fetch lucide-static at the
#                                     version and integrity design/icons.json pins, and write
#                                     Shared/UI/Icons.xcassets and Shared/UI/LucideIcons.swift
#                                     (design/icons/symbols.swift strokes and joins each icon)
#   scripts/design.sh icons --check   write nothing; fail when they are not what `icons` makes
#
# `marks` and `icons` run on the Mac only: AppKit (design/logo/blob/final/render.swift) renders every PNG, so
# no two targets drift by a renderer. It needs no build lease: it compiles one file.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

# marks OUT: write every mark under OUT, a copy of the repo's layout, and list the files it wrote
# in OUT/.marks
marks() {
	OUT=$1
	SRC="$OUT/design/logo/blob/final"
	work=$(mktemp -d)
	mkdir -p "$SRC"
	: >"$OUT/.marks"
	# put PATH: the file at OUT/PATH is a mark; make its folder
	put() {
		mkdir -p "$(dirname "$OUT/$1")"
		echo "$1" >>"$OUT/.marks"
		echo "$OUT/$1"
	}
	svg() { # name: an SVG part, written from stdin
		cat >"$(put "design/logo/blob/final/$1")"
	}

	BODY='<defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#5B9BFF"/><stop offset="1" stop-color="#1A52C0"/></linearGradient></defs>'
	# The Blob in its own units of 600 by 580, centred on 0 0, as Huddle.swift and Huddle.tsx draw it
	BLOB='M0 -290 C188 -290 300 -186 300 4 C300 196 188 290 0 290 C-188 290 -300 196 -300 4 C-300 -186 -188 -290 0 -290 Z'
	EYES='<ellipse cx="-92" cy="-30" rx="46" ry="62"/><ellipse cx="92" cy="-30" rx="46" ry="62"/>'
	INK='fill="none" stroke="#0E1A3A" stroke-linecap="round" stroke-linejoin="round"'
	# The icon's moods (#1317), drawn on the Dock tile and the web favicon while the app runs:
	# asleep (nothing runs, nothing asks) has its eyes shut and a "z" in the tile's corner;
	# quizzical (a question waits) leans its head, raises one brow and has a "?" in the corner.
	# The marks in the corner are white and heavy, to hold at a favicon's 16 px.
	ASLEEP_FACE="<path d=\"M-140 -22 Q-92 22 -44 -22 M44 -22 Q92 22 140 -22\" $INK stroke-width=\"30\"/><path d=\"M-40 100 Q0 122 40 100\" $INK stroke-width=\"26\"/>"
	ASLEEP_MARK='<path d="M770 92 H900 L770 222 H900" fill="none" stroke="#fff" stroke-width="44" stroke-linecap="round" stroke-linejoin="round"/>'
	QUIZZICAL_FACE="<g fill=\"#0E1A3A\"><ellipse cx=\"-92\" cy=\"-24\" rx=\"42\" ry=\"52\"/><ellipse cx=\"92\" cy=\"-34\" rx=\"46\" ry=\"66\"/></g><path d=\"M-140 -110 L-46 -100 M44 -150 Q92 -196 140 -150\" $INK stroke-width=\"28\"/><path d=\"M-60 104 Q-24 82 4 100 Q32 118 62 92\" $INK stroke-width=\"28\"/>"
	QUIZZICAL_MARK='<path d="M778 126 Q778 64 838 64 Q898 64 898 120 Q898 160 842 182 L842 214" fill="none" stroke="#fff" stroke-width="44" stroke-linecap="round" stroke-linejoin="round"/><circle cx="842" cy="276" r="28" fill="#fff"/>'
	# face SMILE [MOOD]: the Blob placed in the 1024 tile, the smile's stroke as given; happy
	# unless a mood is named
	face() {
		case "${2:-}" in
		asleep) INSIDE=$ASLEEP_FACE MARK=$ASLEEP_MARK TILT= ;;
		quizzical) INSIDE=$QUIZZICAL_FACE MARK=$QUIZZICAL_MARK TILT=' rotate(-7)' ;;
		*) INSIDE="<g fill=\"#0E1A3A\">$EYES</g><path d=\"M-64 80 Q0 150 64 80\" $INK stroke-width=\"$1\"/>" MARK= TILT= ;;
		esac
		echo "<g transform=\"translate(512 516) scale(.9)$TILT\"><path d=\"$BLOB\" fill=\"none\" stroke=\"#3A78E6\" stroke-width=\"56\" stroke-linejoin=\"round\"/><path d=\"$BLOB\" fill=\"#fff\"/>$INSIDE</g>$MARK"
	}
	FACE=$(face 28)
	# At 32 px and under the smile's thin stroke is lost, so those sizes draw it heavier
	SMALL=$(face 64)
	SVG='<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024" width="1024" height="1024">'
	TILE='<rect width="1024" height="1024" rx="230" fill="url(#g)"/>'

	# tile: the rounded square on its own (favicons, the docs logo, www's mark)
	echo "$SVG$BODY$TILE$FACE</svg>" | svg tile.svg
	# tile-small: the tile with the heavy smile, for the favicons at 16 and 32 px
	echo "$SVG$BODY$TILE$SMALL</svg>" | svg tile-small.svg
	# ios: full bleed, square; iOS rounds the corners itself
	echo "$SVG$BODY<rect width=\"1024\" height=\"1024\" fill=\"url(#g)\"/>$FACE</svg>" | svg ios.svg
	for MOOD in asleep quizzical; do
		echo "$SVG$BODY$TILE$(face 28 $MOOD)</svg>" | svg tile-$MOOD.svg
	done

	dragon="$root/design/logo/dragon-rider/assets"
	# Give the vector a menu bar size and keep its viewBox and paths.
	sed 's/width="100" height="100"/width="18" height="18"/' "$dragon/menu-template.svg" \
		>"$(put App/Resources/Assets.xcassets/MenuBarDragon.imageset/menu-bar.svg)"

	swiftc -O -o "$work/render" "$root/design/logo/blob/final/render.swift"
	render() { # svg size path
		"$work/render" "$SRC/$1" "$2" "$(put "$3")"
	}
	# Use the approved Mac icons at their native resolutions.
	MAC=App/Resources/Assets.xcassets/AppIcon.appiconset
	for s in 16 32 128 256 512; do
		two="$dragon/mac-icon-$((s * 2)).png"
		[ "$s" -ne 512 ] || two="$dragon/dock-active-1024.png"
		cp "$dragon/mac-icon-$s.png" "$(put "$MAC/icon_${s}x${s}.png")"
		cp "$two" "$(put "$MAC/icon_${s}x${s}@2x.png")"
	done

	# The approved iPhone and iPad icon is full bleed and has no alpha.
	cp "$root/design/logo/dragon-rider/assets/iphone-ipad-icon-1024.png" \
		"$(put Remote/Resources/Assets.xcassets/AppIcon.appiconset/icon-1024.png)"

	render tile.svg 1024 design/logo/blob/final/tile-1024.png

	# Copy the approved web and docs assets from the production artwork.
	copy_dragon() { cp "$dragon/$1" "$(put "$2")"; }
	copy_dragon favicon-active.ico Web/assets/favicon.ico
	copy_dragon favicon-idle.ico Web/assets/favicon-asleep.ico
	copy_dragon favicon-needs-attention.ico Web/assets/favicon-quizzical.ico
	copy_dragon web-icon-192.png Web/assets/icon-192.png
	copy_dragon web-icon-512.png Web/assets/icon-512.png
	copy_dragon web-maskable-512.png Web/assets/icon-maskable-512.png
	copy_dragon apple-touch-icon-180.png Web/assets/apple-touch-icon.png
	copy_dragon site-docs-logo.svg Web/assets/dragon-rider.svg
	copy_dragon site-docs-logo-256.png Shared/UI/BrandAssets.xcassets/DragonRiderMark.imageset/dragon-rider.png
	copy_dragon site-docs-logo.svg www/assets/icon.svg
	copy_dragon favicon-active.ico www/assets/favicon.ico
	copy_dragon favicon-active-32.png www/assets/favicon.png
	copy_dragon apple-touch-icon-180.png www/assets/apple-touch-icon.png
	copy_dragon wordmark-light.svg www/assets/wordmark-light.svg
	copy_dragon wordmark-dark.svg www/assets/wordmark-dark.svg
	copy_dragon favicon-active-32.png docs/assets/favicon.png
	copy_dragon site-docs-logo-256.png docs/assets/logo.png
	copy_dragon favicon-active.ico docs/favicon.ico
	copy_dragon site-docs-logo.svg Go/internal/paperpage/dragon-rider.svg
	copy_dragon site-docs-logo.svg deploy/site/www/oauth/dragon-rider.svg

	# The Dock uses the approved idle and needs-attention assets.
	cp "$dragon/dock-idle-1024.png" "$(put App/Resources/Assets.xcassets/DockAsleep.imageset/dock.png)"
	cp "$dragon/dock-needs-attention-1024.png" "$(put App/Resources/Assets.xcassets/DockQuizzical.imageset/dock.png)"
	for MOOD in asleep quizzical; do
		render tile-$MOOD.svg 1024 design/logo/blob/final/tile-$MOOD-1024.png
	done
	rm -rf "$work"
}

case "${1:-} ${2:-}" in
"gen ")
	# Through Nx (#5628): a cache hit writes what the same tokens made before. With no pinned
	# Node here, the generator itself.
	. "$root/scripts/node.sh"
	use_pinned_node
	if have_pinned_node; then exec "$root/scripts/nx.sh" run design:gen; fi
	exec python3 "$root/scripts/design.py" gen
	;;
"check ") exec python3 "$root/scripts/design.py" check ;;
"selftest ") exec python3 "$root/scripts/design.py" --selftest ;;
"marks ")
	marks "$root"
	rm "$root/.marks"
	;;
"marks --check")
	MOST=8
	out=$(mktemp -d)
	trap 'rm -rf "$out"' EXIT
	marks "$out" >/dev/null
	swiftc -O -o "$out/.render" "$root/design/logo/blob/final/render.swift"
	stale=0
	while read -r f; do
		cmp -s "$out/$f" "$root/$f" && continue
		# A PNG may differ by a few levels from the Mac that made it (CI's GPU is a virtual one):
		# the same size and at most $MOST/255 on every channel is the same mark
		case "$f" in
		*.png) [ -f "$root/$f" ] && why=$("$out/.render" same "$out/$f" "$root/$f" "$MOST") && continue ;;
		*) why= ;;
		esac
		echo "design.sh: $f is not what \`scripts/design.sh marks\` makes${why:+ ($why)}" >&2
		stale=1
	done <"$out/.marks"
	if [ "$stale" = 1 ]; then
		echo "design.sh: run scripts/design.sh marks and commit what it writes" >&2
		exit 1
	fi
	echo "design.sh: every mark matches its source ($(wc -l <"$out/.marks" | tr -d ' ') files)"
	;;
"icons " | "icons --check")
	# lucide-static's npm tarball, at the version and integrity design/icons.json pins: the SVGs
	# are data, so nothing of the package runs
	work=$(mktemp -d)
	trap 'rm -rf "$work"' EXIT
	pin() { python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["lucide"][sys.argv[2]])' "$root/design/icons.json" "$1"; }
	version=$(pin version)
	curl -fsSL -o "$work/lucide.tgz" "https://registry.npmjs.org/lucide-static/-/lucide-static-$version.tgz"
	got="sha512-$(openssl dgst -sha512 -binary "$work/lucide.tgz" | openssl base64 -A)"
	if [ "$got" != "$(pin integrity)" ]; then
		echo "design.sh: lucide-static $version is not the tarball design/icons.json pins ($got)" >&2
		exit 1
	fi
	tar -xzf "$work/lucide.tgz" -C "$work" package/icons package/LICENSE
	mkdir -p "$work/out"
	swift "$root/design/icons/symbols.swift" "$root/design/icons.json" "$work/package/icons" "$work/out"
	mkdir -p "$work/out/design/icons" && cp "$work/package/LICENSE" "$work/out/design/icons/LICENSE"
	if [ "${2:-}" = --check ]; then
		stale=0
		for f in Shared/UI/Icons.xcassets Shared/UI/LucideIcons.swift design/icons/LICENSE; do
			diff -r "$work/out/$f" "$root/$f" >/dev/null 2>&1 || { echo "design.sh: $f is not what \`scripts/design.sh icons\` makes" >&2; stale=1; }
		done
		[ "$stale" = 0 ] || exit 1
		echo "design.sh: the Lucide symbols are what design/icons.json makes"
	else
		rm -rf "$root/Shared/UI/Icons.xcassets"
		cp -R "$work/out/Shared/UI/Icons.xcassets" "$root/Shared/UI/Icons.xcassets"
		cp "$work/out/Shared/UI/LucideIcons.swift" "$root/Shared/UI/LucideIcons.swift"
		cp "$work/out/design/icons/LICENSE" "$root/design/icons/LICENSE"
		echo "design.sh: wrote $(find "$root/Shared/UI/Icons.xcassets" -name "*.symbolset" -type d | wc -l | tr -d " ") Lucide symbols"
	fi
	;;
*)
	echo "usage: scripts/design.sh gen | check | selftest | marks [--check] | icons [--check]" >&2
	exit 2
	;;
esac
