"""Export the Dragon Rider artwork with the repository's native SVG renderer."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET

HERE = Path(__file__).resolve().parent
DESIGN = HERE.parents[1]
SOURCE = HERE / "source"
SIZES = (16, 24, 32)
LIGHT = "#f4f2ed"
INK = "#262522"
SVG_NS = "{http://www.w3.org/2000/svg}"
TOKENS = json.loads((DESIGN / "tokens.json").read_text())["color"]
ATTENTION = TOKENS["line"]["attention"]["$value"]
STATES = ("active", "idle", "needs-attention")


def svg(title, content, box="0 0 100 100"):
    _, _, width, height = box.split()
    return (
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{width}" height="{height}" '
        f'viewBox="{box}" role="img" aria-labelledby="title">\n'
        f'  <title id="title">{title}</title>\n{content}\n</svg>\n'
    )


def mark(small=False, dark=False, mono=False):
    name = "14a-small-cobalt.svg" if small else "14a-cobalt.svg"
    paths = ET.parse(SOURCE / name).getroot().findall(f"{SVG_NS}path")
    lines = []
    for index, path in enumerate(paths):
        # A single silhouette keeps the head clear at menu-bar size. Retain the
        # near orbit with a break where it crosses the neck.
        if mono and index == 0:
            continue
        fill = path.attrib["fill"]
        if index == 1 and dark:
            fill = LIGHT
        if mono:
            fill = "#000000" if not dark else LIGHT
        rule = ' fill-rule="evenodd"' if "fill-rule" in path.attrib else ""
        lines.append(f'  <path fill="{fill}"{rule} d="{path.attrib["d"]}"/>')
        if mono and index == 1:
            lines.append('  <path d="M34 83L61 68" fill="none" stroke="#000" stroke-width="9"/>')
    if mono:
        # Apply the crossing as an alpha cut in the neck only. The front band
        # remains solid, with a narrow transparent seam above it.
        neck, cut, orbit = lines
        return (
            '  <defs><mask id="neck" maskUnits="userSpaceOnUse" x="0" y="0" width="100" height="100">'
            '<rect width="100" height="100" fill="#fff"/>' + cut + '</mask></defs>\n'
            f'  <g mask="url(#neck)">{neck}</g>\n{orbit}'
        )
    return "\n".join(lines)


def badge(state):
    if state == "active":
        return ""
    backing = '<circle cx="77" cy="77" r="22" fill="#262522"/>'
    if state == "idle":
        glyph = '<circle cx="77" cy="77" r="12" fill="none" stroke="#f4f2ed" stroke-width="7"/>'
    else:
        glyph = (
            f'<circle cx="77" cy="77" r="18" fill="{ATTENTION}"/>'
            '<path d="M77 67V77" stroke="#262522" stroke-width="6" stroke-linecap="round"/>'
            '<circle cx="77" cy="85" r="3" fill="#262522"/>'
        )
    return backing + glyph


def tile(platform, state="active", small=False):
    radius = 0 if platform == "mask" else 23
    content = (
        f'<rect width="100" height="100" rx="{radius}" fill="{INK}"/>\n'
        f'<g transform="translate(21 20) scale(.59)">\n{mark(small, dark=True)}\n</g>'
    ) if platform == "mask" else (
        f'<rect width="100" height="100" rx="{radius}" fill="{INK}"/>\n'
        f'<g transform="translate(10 6) scale(.80)">\n{mark(small, dark=True)}\n'
        f'{badge(state)}\n</g>'
    )
    if platform == "mac":
        content = f'<g transform="translate(9.765625 9.765625) scale(.8046875)">\n{content}\n</g>'
    return svg(f"Dragon Rider {state}", content)


def export(renderer):
    out = HERE / "assets"
    out.mkdir(exist_ok=True)

    def write(name, content):
        (out / name).write_text(content)

    def png(name, content, size, *, opaque=False):
        with tempfile.TemporaryDirectory() as work:
            src = Path(work) / "icon.svg"
            src.write_text(content)
            mode = ["opaque"] if opaque else []
            subprocess.run([renderer, src, str(size), out / name, *mode], check=True)

    for dark in (False, True):
        theme = "dark" if dark else "light"
        for small in (False, True):
            suffix = "-small" if small else ""
            write(f"mark-{theme}{suffix}.svg", svg("Dragon Rider", mark(small, dark)))
            write(f"mono-{theme}{suffix}.svg", svg("Dragon Rider", mark(small, dark, mono=True)))
        word = ET.parse(SOURCE / "wordmark-type.svg").getroot()
        lettering = word.find(f"{SVG_NS}path").attrib["d"]
        fill = LIGHT if dark else INK
        content = f'{mark(dark=dark)}\n  <path fill="{fill}" d="{lettering}"/>'
        write(f"wordmark-{theme}.svg", svg("Dragon Rider SEP", content, word.attrib["viewBox"]))

    write("menu-template.svg", svg("Dragon Rider menu icon", mark(small=True, mono=True)))
    for state in STATES:
        write(f"dock-{state}.svg", tile("mac", state))
        png(f"dock-{state}-1024.png", tile("mac", state), 1024)
        for size in SIZES:
            png(f"favicon-{state}-{size}.png", tile("web", state, small=size < 32), size)
        subprocess.run([renderer, "ico", out / f"favicon-{state}.ico",
                        *(out / f"favicon-{state}-{size}.png" for size in SIZES)], check=True)

    for size in (16, 32, 64, 128, 256, 512):
        png(f"mac-icon-{size}.png", tile("mac", small=size < 32), size)

    write("mask-safe.svg", tile("mask"))
    png("iphone-ipad-icon-1024.png", tile("mask"), 1024, opaque=True)
    png("web-maskable-512.png", tile("mask"), 512, opaque=True)
    png("apple-touch-icon-180.png", tile("mask"), 180, opaque=True)
    for size in (192, 512):
        png(f"web-icon-{size}.png", tile("web"), size)
    png("site-docs-logo-256.png", tile("web"), 256)
    write("site-docs-logo.svg", tile("web"))


if __name__ == "__main__":
    export(str(Path(sys.argv[1]).resolve()))
