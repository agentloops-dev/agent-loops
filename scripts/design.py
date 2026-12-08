#!/usr/bin/env python3
"""The design system's CSS token files, written from design/tokens.json (#4602).

    python3 scripts/design.py gen        write every output below
    python3 scripts/design.py check      write nothing; fail when an output is not what
                                         design/tokens.json makes
    python3 scripts/design.py --selftest

Each output is the same tokens as CSS custom properties, with the dark values where its
surface looks for them:

    Web/src/theme/tokens.css        the web page; paper.css imports it
    www/tokens.css                  agentloops.dev
    docs/stylesheets/tokens.css     the docs site (Material's slate scheme is the dark)
    Go/internal/forgepages/tokens.css   the forge connector pages, as light-dark() pairs
    Go/internal/paperpage/tokens.css    the hosted sign-in pages, the connector sign-in loopback page
                                        and the org OIDC page, inlined in each (#4617)
    deploy/site/www/oauth/tokens.css    the OAuth hand-back pages (#4617)

and the colours as Go, for the terminal client (#6446):

    Go/cmd/dragon/tokens_gen.go      each colour's light and dark value; dragon maps them to ANSI

and the token tables on the docs' design-system page (#4604), docs/reference/design-system.md:
gen writes each table between its `<!-- design.sh gen: NAME -->` and `<!-- /design.sh gen -->`
lines and leaves the rest of the page as it is. The same page's Components table comes from
design/components.json (#8627): each standard component, the file and symbol that draw it on the
Mac and Remote and on the web, its states and its tier. check also fails when a component's file
is gone or no longer names its symbol.

Our own code rather than Style Dictionary: every output needs a format of its own (the
web page's must stay byte-equal to what paper.css held, the docs' dark follows Material's
scheme attribute), so a library would only read the JSON, and it would bring a Node
package tree into a text check that runs in CI's lint.
"""
import json
import pathlib
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
SOURCE = ROOT / "design" / "tokens.json"
COMPONENTS = ROOT / "design" / "components.json"
DARK = "dev.agentloops.dark"
ALPHA = "dev.agentloops.alpha"
EASING = "dev.agentloops.easing"
HEADER = "/* Made by scripts/design.sh gen from design/tokens.json (#4602). Do not edit: change the\n   JSON and run gen again. */\n"


def tokens(tree, path=()):
    """Every token in the tree, in its order, as (path, token, $type)."""
    found = []
    kind = tree.get("$type")
    for key, value in tree.items():
        if key.startswith("$") or not isinstance(value, dict):
            continue
        if "$value" in value:
            found.append((path + (key,), value, value.get("$type", kind)))
        else:
            for sub_path, token, sub_kind in tokens(value, path + (key,)):
                found.append((sub_path, token, sub_kind or value.get("$type") or kind))
    return found


def name(path):
    """A token's custom property: colours are --paper-*, but for the accent and the groups
    named for what they draw (the tints, the labels, the forge's states, code's inks, the
    timeline, the charts), which keep the names the web page has always used."""
    head, rest = path[0], path[1:]
    if head == "web":
        return "--" + "-".join(rest)
    if head == "color":
        if rest[0] in ("tint", "label", "forge", "code", "timeline", "line", "chart"):
            return "--" + "-".join(rest)
        if rest == ("accent",):
            return "--accent"
        return "--paper-" + "-".join(rest)
    return "--" + "-".join(path)


def colour(hex_value, alpha=None):
    if alpha is None:
        return hex_value
    r, g, b = (int(hex_value[i:i + 2], 16) for i in (1, 3, 5))
    return f"rgb({r} {g} {b} / {round(alpha * 100)}%)"


def dimension(value):
    """A length as CSS; a zero needs no unit."""
    return f"{value['value']:g}{value['unit']}" if value["value"] else "0"


def shadow(value, dark=None):
    """A W3C shadow as CSS: its offsets, blur and spread, then its colour at its alpha; the
    dark one takes the colour and alpha of its dark value."""
    paint = dark or value
    lengths = " ".join(dimension(value[k]) for k in ("offsetX", "offsetY", "blur", "spread") if value[k]["value"] or k != "spread")
    return f"{lengths} {colour(paint['color'], paint['alpha'])}"


def css(token, kind, dark=False):
    """The token's value as CSS, or None when it has no dark value of its own."""
    value = token["$value"]
    extensions = token.get("$extensions", {})
    if kind == "shadow":
        if dark:
            return shadow(value, extensions[DARK]) if DARK in extensions else None
        return shadow(value)
    if kind == "color":
        if dark:
            if DARK not in extensions:
                return None
            value = extensions[DARK]
        return colour(value, extensions.get(ALPHA))
    if dark:
        return None
    if kind == "duration":
        # A motion token is its duration and its curve, so `transition: opacity var(--motion-quick)` reads whole.
        return f"{dimension(value)} {extensions[EASING]}" if EASING in extensions else dimension(value)
    if kind == "fontFamily":
        return ", ".join(f'"{f}"' if " " in f else f for f in value)
    if isinstance(value, dict):
        return dimension(value)
    return f"{value:g}" if isinstance(value, float) else str(value)


def comment(token, indent):
    text = token.get("$description")
    return f"{indent}/* {text} */\n" if text else ""


# What each output holds: the groups, and how the dark is written.
OUTPUTS = {
    # The :root blocks paper.css held before #4602, and the two lines it always had; since #4608
    # also the colours app.css named itself.
    "Web/src/theme/tokens.css": {"groups": ("color", "shadow", "focus", "radius", "space", "sheet-width", "size", "motion", "font", "type", "web"), "dark": "media", "web": True,
                                 # The timeline's feature colours (#8618): the page draws its own on a
                                 # canvas (WorkTimeline.tsx), so they would only add to its budget (#4784).
                                 "skip": ("color.timeline.feature",)},
    "www/tokens.css": {"groups": ("color", "shadow", "focus", "radius", "space", "sheet-width", "size", "motion", "font", "type"), "dark": "media"},
    "docs/stylesheets/tokens.css": {"groups": ("color", "shadow", "focus", "radius", "space", "sheet-width", "size", "motion", "font", "type"), "dark": "material"},
    "Go/internal/forgepages/tokens.css": {"groups": ("color", "shadow", "focus", "radius", "space", "sheet-width", "size", "motion", "font", "type"), "dark": "light-dark"},
    # Pages a person opens in any browser, so the dark is a media query, not light-dark() (#4617).
    "Go/internal/paperpage/tokens.css": {"groups": ("color", "shadow", "focus", "radius", "space", "sheet-width", "size", "motion", "font", "type"), "dark": "media"},
    "deploy/site/www/oauth/tokens.css": {"groups": ("color", "shadow", "focus", "radius", "space", "sheet-width", "size", "motion", "font", "type"), "dark": "media"},
}


GO_OUTPUT = "Go/cmd/dragon/tokens_gen.go"


def go_string(text):
    return json.dumps(text, ensure_ascii=False)


def render_go(source):
    """The colours as a Go table for loops (#6446): its name (the path under color, by dots),
    its light value and its dark value (the light one when it has none). A slice, not a map,
    so gofmt aligns nothing and the order is the JSON's."""
    out = ["// Made by scripts/design.sh gen from design/tokens.json (#4602, #6446). Do not edit:\n",
           "// change the JSON and run gen again.\n\n",
           "package main\n\n",
           "// paletteTokens is every colour token: name, light, dark.\n",
           "var paletteTokens = []paletteToken{\n"]
    for path, token, kind in tokens(source):
        if path[0] != "color" or kind != "color":
            continue
        light = token["$value"]
        dark = token.get("$extensions", {}).get(DARK, light)
        text = token.get("$description")
        if text:
            out.append(f"\t// {' '.join(text.split())}\n")
        out.append(f"\t{{{go_string('.'.join(path[1:]))}, {go_string(light)}, {go_string(dark)}}},\n")
    out.append("}\n")
    return "".join(out)


def render(source, spec):
    skip = spec.get("skip", ())
    chosen = [t for t in tokens(source) if t[0][0] in spec["groups"]
              and not any(".".join(t[0]).startswith(prefix) for prefix in skip)]
    out = [HEADER, "\n"]
    light_selector = ':root, [data-md-color-scheme="default"]' if spec["dark"] == "material" else ":root"
    out.append(light_selector + " {\n  color-scheme: light dark;\n")
    for path, token, kind in chosen:
        value = css(token, kind)
        if spec["dark"] == "light-dark":
            dark = css(token, kind, dark=True)
            if dark is not None:
                value = f"light-dark({value}, {dark})"
        out.append(comment(token, "  "))
        out.append(f"  {name(path)}: {value};\n")
        if spec.get("web") and name(path) == "--accent":
            out.append("  accent-color: var(--accent);\n")
    out.append("}\n")
    darks = [(path, css(token, kind, dark=True)) for path, token, kind in chosen]
    darks = [(path, value) for path, value in darks if value is not None]
    if spec["dark"] == "media":
        out.append("\n@media (prefers-color-scheme: dark) {\n  :root {\n")
        out += [f"    {name(path)}: {value};\n" for path, value in darks]
        out.append("  }\n}\n")
    elif spec["dark"] == "material":
        out.append('\n[data-md-color-scheme="slate"] {\n')
        out += [f"  {name(path)}: {value};\n" for path, value in darks]
        out.append("}\n")
    return "".join(out)


# The docs page whose token tables gen writes (#4604).
PAGE = "docs/reference/design-system.md"
MARK_START = "<!-- design.sh gen: {} -->"
MARK_END = "<!-- /design.sh gen -->"


def cell(text):
    return text.replace("|", "\\|")


def swatch(token, dark=False):
    """A colour as the page shows it: the hex, and its alpha when it has one."""
    extensions = token.get("$extensions", {})
    value = extensions.get(DARK) if dark else token["$value"]
    if value is None:
        return "—"
    alpha = extensions.get(ALPHA)
    return f"`{value}`" + (f" at {round(alpha * 100)}%" if alpha is not None else "")


def size(token):
    value = token["$value"]
    if isinstance(value, dict):
        return f"`{value['value']:g}{value['unit']}`"
    return f"`{value}`"


def code(text):
    return f"`{text}`" if text else "—"


def tables(source):
    """The page's tables, by the name in their marker line."""
    found = tokens(source)

    def group(head):
        return [(path, token) for path, token, kind in found if path[0] == head]

    colour = ["| Token | CSS | Swift | Light | Dark | For |", "|---|---|---|---|---|---|"]
    for path, token in group("color"):
        swift = token.get("$extensions", {}).get("dev.agentloops.swift")
        colour.append(f"| {'.'.join(path[1:])} | `{name(path)}` | {code(swift)} | {swatch(token)} | "
                      f"{swatch(token, dark=True)} | {cell(token.get('$description', ''))} |")
    space = ["| Token | CSS | Swift | Value | For |", "|---|---|---|---|---|"]
    for path, token in group("space") + group("sheet-width"):
        swift = token.get("$extensions", {}).get("dev.agentloops.swift")
        space.append(f"| {'.'.join(path)} | `{name(path)}` | {code(swift)} | {size(token)} | "
                     f"{cell(token.get('$description', ''))} |")
    shape = ["| Token | CSS | Swift | Value | For |", "|---|---|---|---|---|"]
    for path, token in group("radius"):
        swift = token.get("$extensions", {}).get("dev.agentloops.swift")
        shape.append(f"| {'.'.join(path[1:])} | `{name(path)}` | {code(swift)} | {size(token)} | "
                     f"{cell(token.get('$description', ''))} |")
    for path, token in group("shadow") + group("focus"):
        swift = token.get("$extensions", {}).get("dev.agentloops.swift")
        kind = "shadow" if path[0] == "shadow" else "dimension"
        value = f"`{css(token, kind)}`"
        if kind == "shadow":
            value += f"; dark `{css(token, kind, dark=True)}`"
        shape.append(f"| {'.'.join(path)} | `{name(path)}` | {code(swift)} | {value} | "
                     f"{cell(token.get('$description', ''))} |")
    sizes = ["| Token | CSS | Swift | Value | For |", "|---|---|---|---|---|"]
    for path, token in group("size"):
        swift = token.get("$extensions", {}).get("dev.agentloops.swift")
        sizes.append(f"| {'.'.join(path[1:])} | `{name(path)}` | {code(swift)} | {size(token)} | "
                     f"{cell(token.get('$description', ''))} |")
    motion = ["| Token | CSS | Swift | Value | For |", "|---|---|---|---|---|"]
    for path, token in group("motion"):
        swift = token.get("$extensions", {}).get("dev.agentloops.swift")
        motion.append(f"| {'.'.join(path)} | `{name(path)}` | {code(swift)} | `{css(token, 'duration')}` | "
                      f"{cell(token.get('$description', ''))} |")
    fonts = ["| Token | CSS | Stack | For |", "|---|---|---|---|"]
    for path, token in group("font"):
        stack = ", ".join(token["$value"])
        fonts.append(f"| {'.'.join(path[1:])} | `{name(path)}` | `{stack}` | {cell(token.get('$description', ''))} |")
    steps = ["| Step | CSS | Mac | iPhone and iPad | Web | For |", "|---|---|---|---|---|---|"]
    spacing = ["| Token | CSS | Swift | Value | For |", "|---|---|---|---|---|"]
    for path, token in group("type"):
        if path[1] in ("leading", "tracking", "word-spacing"):
            swift = token.get("$extensions", {}).get("dev.agentloops.swift")
            spacing.append(f"| {'.'.join(path[1:])} | `{name(path)}` | {code(swift)} | {size(token)} | "
                           f"{cell(token.get('$description', ''))} |")
            continue
        extensions = token.get("$extensions", {})
        steps.append(f"| {'.'.join(path[1:])} | `{name(path)}` | {code(extensions.get('dev.agentloops.mac'))} | "
                     f"{code(extensions.get('dev.agentloops.ios'))} | {size(token)} | "
                     f"{cell(token.get('$description', ''))} |")
    return {"colour": colour, "shape": shape, "space": space, "size": sizes, "motion": motion, "font": fonts,
            "type": steps, "spacing": spacing}


# A component's file as the Components table shows it: these folders are named once above it.
SHORT = ("Shared/UI/", "Web/src/views/")
TIERS = {"core": "Core", "mac+web": "Mac + web", "web+link": "Web + Mac link", "mac": "Mac only",
         "web": "Web only", "remote": "Remote only"}
CLIENTS = ("apple", "web")


def component_errors(source, exists=lambda path: (ROOT / path).exists(),
                     read=lambda path: (ROOT / path).read_text(encoding="utf-8")):
    """What is wrong in design/components.json: a missing field, an unknown tier, or a file that is
    gone or no longer names its symbol."""
    errors = []
    for component in source["components"]:
        name = component.get("name") or "a component"
        for field in ("name", "need", "states", "tier") + CLIENTS:
            if not component.get(field):
                errors.append(f"design/components.json: {name} has no {field}")
        if component.get("tier") and component["tier"] not in TIERS:
            errors.append(f"design/components.json: {name} has tier {component['tier']!r}, not one of "
                          f"{', '.join(TIERS)}")
        for client in CLIENTS:
            part = component.get(client) or {}
            if not part.get("symbol") and not part.get("note"):
                errors.append(f"design/components.json: {name} has neither a symbol nor a note for {client}")
            path = part.get("file")
            if not path:
                continue
            if not part.get("symbol"):
                errors.append(f"design/components.json: {name} names {path} but no symbol in it")
            elif not exists(path):
                errors.append(f"design/components.json: {name}'s {path} does not exist")
            elif part["symbol"] not in read(path):
                errors.append(f"design/components.json: {name}'s {path} does not name {part['symbol']}")
    return errors


def component_cell(part):
    words = []
    if part.get("file"):
        path = part["file"]
        for prefix in SHORT:
            if path.startswith(prefix):
                path = path[len(prefix):]
        words.append(f"`{part['symbol']}` (`{path}`).")
    elif part.get("symbol") and not part.get("note"):
        words.append(f"`{part['symbol']}`.")
    if part.get("note"):
        words.append(part["note"])
    return cell(" ".join(words))


def components_table(source):
    rows = ["| Component | For | Mac and Remote | Web | States | Tier |", "|---|---|---|---|---|---|"]
    for component in source["components"]:
        rows.append(f"| {cell(component['name'])} | {cell(component['need'])} | "
                    f"{component_cell(component['apple'])} | {component_cell(component['web'])} | "
                    f"{cell(', '.join(component['states']))} | {TIERS[component['tier']]} |")
    return rows


def splice(text, blocks):
    """The page with each marked block replaced by its table; a marker gen does not know, or a
    start with no end, is an error."""
    lines = text.split("\n")
    out = []
    i = 0
    seen = set()
    while i < len(lines):
        line = lines[i]
        out.append(line)
        i += 1
        if not line.startswith("<!-- design.sh gen: "):
            continue
        key = line[len("<!-- design.sh gen: "):-len(" -->")]
        if key not in blocks or line != MARK_START.format(key):
            raise ValueError(f"{PAGE}: no table named {key!r}")
        end = next((j for j in range(i, len(lines)) if lines[j] == MARK_END), None)
        if end is None:
            raise ValueError(f"{PAGE}: {line} has no {MARK_END}")
        out += blocks[key]
        out.append(MARK_END)
        seen.add(key)
        i = end + 1
    missing = sorted(set(blocks) - seen)
    if missing:
        raise ValueError(f"{PAGE}: no marker for {', '.join(missing)}")
    return "\n".join(out)


def outputs():
    source = json.loads(SOURCE.read_text(encoding="utf-8"))
    made = {path: render(source, spec) for path, spec in OUTPUTS.items()}
    made[GO_OUTPUT] = render_go(source)
    components = json.loads(COMPONENTS.read_text(encoding="utf-8"))
    errors = component_errors(components)
    if errors:
        raise ValueError("\n".join(errors))
    page = ROOT / PAGE
    made[PAGE] = splice(page.read_text(encoding="utf-8"),
                        {**tables(source), "components": components_table(components)})
    return made


def selftest():
    source = {
        "color": {"$type": "color",
                  "ground": {"$value": "#ffffff", "$extensions": {DARK: "#000000"}},
                  "shadow": {"$value": "#20242a", "$extensions": {DARK: "#000000", ALPHA: 0.1}},
                  "tint": {"failure": {"$value": "#b4232b", "$extensions": {DARK: "#f08086"}}},
                  "chart": {"1": {"$value": "#2a78d6", "$extensions": {DARK: "#3987e5"}}},
                  "forge": {"fill": {"open": {"$value": "#1f883d", "$extensions": {DARK: "#238636"}}}}},
        "shadow": {"$type": "shadow", "floating": {"$value": {"color": "#1a1918", "alpha": 0.1,
                   "offsetX": {"value": 0, "unit": "px"}, "offsetY": {"value": 4, "unit": "px"},
                   "blur": {"value": 12, "unit": "px"}, "spread": {"value": 0, "unit": "px"}},
                   "$extensions": {DARK: {"color": "#000000", "alpha": 0.4}}}},
        "radius": {"$type": "dimension", "card": {"$value": {"value": 10, "unit": "px"}}},
        "space": {"$type": "dimension", "m": {"$value": {"value": 12, "unit": "px"}}},
        "sheet-width": {"$type": "dimension", "narrow": {"$value": {"value": 420, "unit": "px"}}},
        "size": {"$type": "dimension", "row": {"height": {"$value": {"value": 28, "unit": "px"}}}},
        "motion": {"$type": "duration", "quick": {"$value": {"value": 120, "unit": "ms"}, "$extensions": {EASING: "ease-out"}}},
        "type": {"leading": {"reading": {"$type": "number", "$value": 1.5}}},
        "font": {"$type": "fontFamily", "mono": {"$value": ["ui-monospace", "SF Mono"]}},
    }
    web = render(source, OUTPUTS["Web/src/theme/tokens.css"])
    for want in ("--paper-ground: #ffffff;", "--paper-shadow: rgb(32 36 42 / 10%);",
                 "--tint-failure: #f08086;", "--forge-fill-open: #238636;", "--radius-card: 10px;", "--space-m: 12px;", "--sheet-width-narrow: 420px;", '--font-mono: ui-monospace, "SF Mono";',
                 "--shadow-floating: 0 4px 12px rgb(26 25 24 / 10%);", "--shadow-floating: 0 4px 12px rgb(0 0 0 / 40%);",
                 "--type-leading-reading: 1.5;", "--chart-1: #3987e5;", "--size-row-height: 28px;",
                 "--motion-quick: 120ms ease-out;", "@media (prefers-color-scheme: dark)"):
        assert want in web, (want, web)
    assert "--radius-card" not in web.split("@media")[1], web
    pairs = render(source, OUTPUTS["Go/internal/forgepages/tokens.css"])
    assert "--paper-ground: light-dark(#ffffff, #000000);" in pairs, pairs
    assert "@media" not in pairs, pairs
    docs = render(source, OUTPUTS["docs/stylesheets/tokens.css"])
    assert '[data-md-color-scheme="slate"] {\n  --paper-ground: #000000;' in docs, docs
    go = render_go(source)
    assert '\t{"ground", "#ffffff", "#000000"},\n' in go, go
    assert '\t{"tint.failure", "#b4232b", "#f08086"},\n' in go, go
    assert '\t{"forge.fill.open", "#1f883d", "#238636"},\n' in go, go
    assert "floating" not in go, go
    blocks = tables(source)
    assert "| ground | `--paper-ground` | — | `#ffffff` | `#000000` |  |" in blocks["colour"], blocks
    assert "| shadow | `--paper-shadow` | — | `#20242a` at 10% | `#000000` at 10% |  |" in blocks["colour"], blocks
    assert "| card | `--radius-card` | — | `10px` |  |" in blocks["shape"], blocks
    assert "| space.m | `--space-m` | — | `12px` |  |" in blocks["space"], blocks
    assert "| sheet-width.narrow | `--sheet-width-narrow` | — | `420px` |  |" in blocks["space"], blocks
    assert "| row.height | `--size-row-height` | — | `28px` |  |" in blocks["size"], blocks
    assert "| motion.quick | `--motion-quick` | — | `120ms ease-out` |  |" in blocks["motion"], blocks
    page = "# P\n<!-- design.sh gen: colour -->\nold\n<!-- /design.sh gen -->\nafter\n"
    small = {"colour": ["| new |"]}
    assert splice(page, small) == "# P\n<!-- design.sh gen: colour -->\n| new |\n<!-- /design.sh gen -->\nafter\n"
    assert splice(splice(page, small), small) == splice(page, small)
    for bad in ("<!-- design.sh gen: colour -->\nold\n", "<!-- design.sh gen: nope -->\n<!-- /design.sh gen -->\n", "x\n"):
        try:
            splice(bad, small)
        except ValueError:
            continue
        raise AssertionError(bad)
    parts = {"components": [
        {"name": "Banner", "need": "A message | a pane.", "states": ["info", "failure"], "tier": "core",
         "apple": {"symbol": "PaneBanner", "file": "Shared/UI/Messages.swift"},
         "web": {"symbol": "MessageBanner", "file": "Web/src/views/MessageKinds.tsx", "note": "See `Cards.tsx`."}},
        {"name": "Switch", "need": "On or off.", "states": ["on"], "tier": "mac+web",
         "apple": {"symbol": "Toggle", "note": "SwiftUI `Toggle`."},
         "web": {"symbol": ".switch-row", "file": "Web/src/styles/sheets.css"}}]}
    files = {"Shared/UI/Messages.swift": "struct PaneBanner", "Web/src/views/MessageKinds.tsx": "MessageBanner",
             "Web/src/styles/sheets.css": ".switch-row {"}
    assert component_errors(parts, files.__contains__, files.get) == [], component_errors(parts, files.__contains__, files.get)
    rows = components_table(parts)
    assert rows[2] == ("| Banner | A message \\| a pane. | `PaneBanner` (`Messages.swift`). | "
                       "`MessageBanner` (`MessageKinds.tsx`). See `Cards.tsx`. | info, failure | Core |"), rows
    assert rows[3] == ("| Switch | On or off. | SwiftUI `Toggle`. | `.switch-row` (`Web/src/styles/sheets.css`). | "
                       "on | Mac + web |"), rows
    files["Shared/UI/Messages.swift"] = "struct Banner"
    del files["Web/src/styles/sheets.css"]
    parts["components"][1]["tier"] = "everywhere"
    errors = component_errors(parts, files.__contains__, files.get)
    assert len(errors) == 3 and "does not name PaneBanner" in errors[0] and "tier" in errors[1] \
        and "does not exist" in errors[2], errors
    print("design.py: selftest passed")


def main(argv):
    command = argv[1] if len(argv) > 1 else ""
    if command == "--selftest":
        selftest()
        return 0
    if command not in ("gen", "check"):
        print("usage: scripts/design.sh gen | check", file=sys.stderr)
        return 2
    stale = []
    try:
        made = outputs()
    except ValueError as error:
        print(f"design.sh: {error}", file=sys.stderr)
        return 1
    for path, text in made.items():
        target = ROOT / path
        current = target.read_text(encoding="utf-8") if target.exists() else None
        if current == text:
            continue
        if command == "gen":
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text(text, encoding="utf-8")
            print(f"design.sh: wrote {path}")
        else:
            stale.append(path)
    if stale:
        for path in stale:
            print(f"design.sh: {path} is not what design/tokens.json and design/components.json make; "
                  "run scripts/design.sh gen and commit it", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
