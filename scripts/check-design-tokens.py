#!/usr/bin/env python3
"""Check Swift and web design token use (#7643) and that only standard components are used (#8628).

Token rules fail on any finding not in design/usage-baseline.txt. Component rules read their
allow-lists from the "lint" block of design/components.json and fail when a file's count of a
rule is over design/lint-baseline.json, or under it: then lower the baseline in the same PR
(scripts/lint.sh --baseline design-tokens), so it only goes down (#8607). A
`design-token-ignore <rule>: <reason>` comment lets one use through; it is a design-system
change, so it waits for Alex (#8626)."""
import argparse
from bisect import bisect_right
from collections import Counter
from hashlib import sha256
import json
from pathlib import Path
import re
import subprocess

ROOT = Path(__file__).resolve().parent.parent
BASELINE = "design/usage-baseline.txt"
COMPONENTS = "design/components.json"
COMPONENT_BASELINE = "design/lint-baseline.json"
PLACES = ("App/Sources", "Remote/Sources", "Shared/UI", "Web/src")
NUMBER = r"[+-]?(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)"
SWIFT = {
    "radius": rf"(?:\bcornerRadius\s*:|\.cornerRadius\s*\()\s*{NUMBER}",
    "type-step": r"\.font\s*\(\s*\.system\s*\(\s*size\s*:",
    "shadow": r"\.shadow\s*\(",
    "gradient": r"\b(?:Linear|Radial|Elliptical|Angular|Mesh)Gradient\s*\(|\.gradient\b"
                r"|\.(?:linear|radial|elliptical|angular|conic)Gradient\s*\(",
    "glass": r"\bGlassEffectContainer\b|\.(?:glassEffect\w*|glass|glassProminent)\b",
    "material": r"\.(?:(?:ultraThin|thin|regular|thick|ultraThick|bar)Material)"
                r"\b|\bMaterial\s*\.",
    "alert": r"\.alert\s*\(",
    # A pill on the page casts no shadow (#8918): .paperPill(). One that floats says why.
    "pill-shadow": r"\.paperRaised\s*\(\s*in\s*:\s*(?:\.capsule\b|Capsule\s*\()",
}
CSS = {
    "radius": r"(?<![\w-])border-radius\s*:\s*([^;{}]+)",
    "type-step": r"(?<![\w-])font-size\s*:\s*([^;{}]+)",
    "shadow": r"(?<![\w-])box-shadow\s*:\s*([^;{}]+)",
    "gradient": r"\b(?:[\w-]+-)?gradient\s*\(",
}
INLINE_STYLE = {"inline-style": r"(?<![\w:-])style\s*=\s*\{\s*\{"}
COLOURS = ("primary|secondary|tertiary|quaternary|accentColor|white|black|red|green|blue|orange|yellow|"
           "pink|purple|gray|mint|teal|cyan|indigo|brown")
# Component rules (#8628). A group named value is checked against the rule's allow list.
SWIFT_COMPONENTS = {
    "button-style": r"\.buttonStyle\s*\(\s*\.?(?P<value>\w+)",
    "toggle-style": r"\.toggleStyle\s*\(\s*\.?(?P<value>\w+)",
    "confirmation-dialog": r"\.confirmationDialog\s*\(",
    "colour-opacity": rf"(?:\b(?:Color|Paper|StateTint)(?:\s*\.\s*\w+)+|(?<![\w)\]])\.(?:{COLOURS}))"
                      rf"\s*\.opacity\s*\(\s*{NUMBER}\s*\)",
}
WEB_COMPONENTS = {"dialog": r"<dialog\b"}
CSS_NUMBER = re.compile(rf"(?<![\w.-]){NUMBER}(?:[eE][+-]?[0-9]+)?(?:[a-zA-Z]+|%)?(?![\w-])")
CSS_IMPORTANT = re.compile(r"\s*!\s*important\s*$", re.I)
QUOTED = r'"""[\s\S]*?"""|"(?:\\[\s\S]|[^"\\\n])*"|\'(?:\\[\s\S]|[^\'\\\n])*\''
BLOCK_COMMENT = r"/\*[\s\S]*?\*/"
LINE_COMMENT = r"//[^\n]*"
SUPPRESSION = re.compile(r"design-token-ignore\s+([\w-]+):\s*(\S[^\n]*)")


def source_and_suppressions(text, suffix, breaks):
    """Blank comments and strings, and keep the offsets of the code."""
    suppressions = set()
    quotes = QUOTED + (r"|`(?:\\[\s\S]|[^`\\])*`" if suffix != ".swift" else "")
    comments = BLOCK_COMMENT + ("|" + LINE_COMMENT if suffix != ".css" else "")
    tokens = re.compile(rf"{quotes}|(?P<comment>{comments})")

    def blank(match):
        if match.group("comment"):
            comment = match.group().removeprefix("/*").removeprefix("//").removesuffix("*/")
            for offset, line in enumerate(comment.splitlines()):
                suppression = SUPPRESSION.fullmatch(line.strip())
                if suppression:
                    suppressions.add((bisect_right(breaks, match.start()) + offset, suppression[1]))
        return re.sub(r"[^\n]", " ", match.group())

    return tokens.sub(blank, text), suppressions


def findings(path, text, shadows):
    suffix = Path(path).suffix
    if path.startswith("Web/src/theme/"):
        return
    patterns = {
        ".swift": SWIFT,
        ".css": CSS,
        ".jsx": INLINE_STYLE,
        ".tsx": INLINE_STYLE,
    }.get(suffix, {})
    if not patterns:
        return
    breaks = [match.start() for match in re.finditer("\n", text)]
    source, suppressions = source_and_suppressions(text, suffix, breaks)
    lines = source.splitlines()
    for rule, pattern in patterns.items():
        if rule == "alert" and path == "Shared/UI/HeldAlert.swift":
            continue
        for match in re.finditer(pattern, source, re.I if suffix == ".css" else 0):
            if suffix == ".css" and rule in {"radius", "type-step"}:
                if not CSS_NUMBER.search(match[1]):
                    continue
            if suffix == ".css" and rule == "shadow":
                value = CSS_IMPORTANT.sub("", match[1]).strip()
                token = re.fullmatch(r"var\(\s*(--[\w-]+)\s*\)", value)
                if value.lower() == "none" or (token and token[1] in shadows):
                    continue
            line = bisect_right(breaks, match.start())
            if (line, rule) not in suppressions:
                context = match[0] if suffix == ".css" else match[0] + " " + lines[line]
                key = sha256(" ".join(context.split()).encode()).hexdigest()[:16]
                yield line + 1, rule, f"{path} {rule} {key}"


def standard_files(components):
    """The files that draw a standard component: no component rule checks them."""
    files = set(components.get("lint", {}).get("files", []))
    for component in components["components"]:
        for client in ("apple", "web"):
            if component.get(client, {}).get("file"):
                files.add(component[client]["file"])
    return files


def component_findings(path, text, components, standard):
    """(line, rule) for each use of a component that is not the standard one."""
    suffix = Path(path).suffix
    patterns = {".swift": SWIFT_COMPONENTS, ".jsx": WEB_COMPONENTS, ".tsx": WEB_COMPONENTS}.get(suffix)
    if not patterns or path in standard:
        return
    rules = components.get("lint", {}).get("rules", {})
    breaks = [match.start() for match in re.finditer("\n", text)]
    source, suppressions = source_and_suppressions(text, suffix, breaks)
    for rule, pattern in patterns.items():
        allow = set(rules.get(rule, {}).get("allow", []))
        for match in re.finditer(pattern, source):
            if "value" in match.groupdict() and match["value"] in allow:
                continue
            line = bisect_right(breaks, match.start())
            if (line, rule) not in suppressions:
                yield line + 1, rule


def scan():
    registry = json.loads((ROOT / "design/tokens.json").read_text())
    shadows = {
        f"--shadow-{name}"
        for group in (registry["shadow"], registry.get("web", {}).get("shadow", {}))
        for name in group if not name.startswith("$")
    }
    paths = subprocess.check_output(
        ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", *PLACES],
        cwd=ROOT, text=True,
    )
    components = json.loads((ROOT / COMPONENTS).read_text())
    standard = standard_files(components)
    tokens, uses = [], []
    for name in sorted(set(paths.split("\0"))):
        path = ROOT / name
        if path.suffix in {".swift", ".css", ".jsx", ".tsx"} and path.is_file():
            text = path.read_text()
            for line, rule, key in sorted(findings(name, text, shadows)):
                tokens.append((name, line, rule, key))
            for line, rule in sorted(component_findings(name, text, components, standard)):
                uses.append((name, line, rule))
    return tokens, uses, components["lint"]["rules"]


def ratchet(uses, baseline):
    """Compare the component uses with the baseline: (over, under, lowered). over maps (file, rule)
    to (count, allowed) where there are more uses than the baseline allows; under where there are
    fewer. lowered is the baseline with each count taken down to today's, never up."""
    counts = Counter((name, rule) for name, _, rule in uses)
    allowed = Counter({(name, rule): count for name, rules in baseline.items() for rule, count in rules.items()})
    over = {key: (counts[key], allowed[key]) for key in counts if counts[key] > allowed[key]}
    under = {key: (counts[key], allowed[key]) for key in allowed if counts[key] < allowed[key]}
    lowered = {}
    for (name, rule), count in sorted(allowed.items()):
        if min(count, counts[(name, rule)]):
            lowered.setdefault(name, {})[rule] = min(count, counts[(name, rule)])
    return over, under, lowered


def selftest():
    swift = "App/Sources/View.swift"
    css = "Web/src/styles/view.css"
    web = "Web/src/View.tsx"
    shadows = {"--shadow-floating"}

    def rules(path, source):
        return [rule for _, rule, _ in findings(path, source, shadows)]

    assert rules(swift, """
        RoundedRectangle(cornerRadius:
            2.5)
        .font(
            .system(size: 12))
        .shadow(radius: 5)
        AngularGradient(colors: colors, center: .center)
        .glassEffect(.regular)
        .background(.ultraThinMaterial)
        .alert("Hello", isPresented: $shown) {}
        .paperRaised(in:
            Capsule())
    """) == list(SWIFT)
    assert rules(swift, """
        RoundedRectangle(cornerRadius: Paper.Radius.code)
        .paperShadow(.floating)
        // .shadow(radius: 9)
        let example = ".font(.system(size: 8))"
        .shadow(radius: 1) // design-token-ignore shadow: This is a focus ring.
        .paperPill()
        .paperRaised(in: RoundedRectangle(cornerRadius: Paper.Radius.floating))
        .paperRaised(in: .capsule) // design-token-ignore pill-shadow: It floats over the page.
    """) == []
    assert rules(swift, ".shadow(radius: 1) // design-token-ignore shadow: ") == ["shadow"]
    assert rules("Shared/UI/HeldAlert.swift", '.alert("Title") {}') == []
    assert rules(css, """
        .view {
            BORDER-RADIUS: var(--radius-code) 4px;
            font-size:
                .75rem;
            box-shadow: 0 0 4px var(--accent);
            background: repeating-linear-gradient(var(--paper), var(--accent));
        }
    """) == list(CSS)
    assert rules(css, """
        .view { border-radius: var(--radius-code2); font-size: var(--type-small); }
        .view { box-shadow: var( --shadow-floating ) !important; }
        .view { box-shadow: none; }
        /* .view { font-size: 12px; } */
        .view { font-size: 9px; /* design-token-ignore type-step: Matches the image. */ }
    """) == []
    assert rules("Web/src/theme/view.css", ".view { font-size: 12px; }") == []
    assert rules(web, "<View style={\n { width: 20 }} />") == ["inline-style"]
    assert rules(web, '<View data-code="style={{}}" style={style} />') == []
    assert rules(web, "<View style={{ /* design-token-ignore inline-style: User width. */ x }} />") == []
    original = list(findings(swift, ".shadow(radius: 3)", shadows))
    shifted = list(findings(swift, "\n  .shadow(radius: 3) // old", shadows))
    assert original[0][2] == shifted[0][2] and shifted[0][0] == 2
    components = {
        "components": [{"apple": {"file": "Shared/UI/HeldAlert.swift"}, "web": {}}],
        "lint": {"files": ["Web/src/views/Modal.tsx"], "rules": {
            "button-style": {"allow": ["paper", "paperProminent"]}, "toggle-style": {"allow": ["switch"]}}},
    }
    standard = standard_files(components)

    def uses(path, source):
        return [rule for _, rule in component_findings(path, source, components, standard)]

    assert uses(swift, """
        .buttonStyle(.bordered)
        .buttonStyle(RowStyle())
        .toggleStyle(.checkbox)
        .confirmationDialog("Delete?", isPresented: $shown) {}
        .foregroundStyle(Color.red.opacity(0.4))
        .background(Paper.ink .opacity(0.1))
        .fill(.secondary.opacity(0.2))
    """) == ["button-style", "button-style", "toggle-style", "confirmation-dialog",
             "colour-opacity", "colour-opacity", "colour-opacity"]
    assert uses(swift, """
        .buttonStyle(.paper)
        .buttonStyle( .paperProminent )
        .toggleStyle(.switch)
        .opacity(0.5)
        .foregroundStyle(Paper.ink.opacity(fade))
        // .buttonStyle(.bordered)
        let example = ".confirmationDialog("
        .buttonStyle(.link) // design-token-ignore button-style: A link in running text.
    """) == []
    assert uses("Shared/UI/HeldAlert.swift", '.confirmationDialog("Title") {}') == []
    assert uses(web, "<dialog open>{children}</dialog>") == ["dialog"]
    assert uses("Web/src/views/Modal.tsx", "<dialog ref={ref}>") == []
    assert uses(web, 'const tag = "<dialog>";') == []
    found = [("A.swift", 1, "button-style"), ("A.swift", 2, "button-style"), ("B.swift", 1, "dialog")]
    over, under, lowered = ratchet(found, {"A.swift": {"button-style": 1}, "C.swift": {"dialog": 2}})
    assert over == {("A.swift", "button-style"): (2, 1), ("B.swift", "dialog"): (1, 0)}
    assert under == {("C.swift", "dialog"): (0, 2)}
    assert lowered == {"A.swift": {"button-style": 1}}
    assert ratchet(found[:1], {"A.swift": {"button-style": 2}})[2] == {"A.swift": {"button-style": 1}}
    print("check-design-tokens: selftest passed")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--selftest", action="store_true")
    mode.add_argument("--prune-baseline", action="store_true")
    args = parser.parse_args()
    if args.selftest:
        selftest()
        return 0

    tokens, uses, rules = scan()
    path = ROOT / BASELINE
    remaining = Counter(path.read_text().splitlines())
    kept = []
    failed = False
    for name, line, rule, key in tokens:
        if remaining[key]:
            remaining[key] -= 1
            kept.append(key)
            continue
        print(f"{name}:{line}: {rule}: use a design token or add a design-token-ignore comment with a reason")
        failed = True
    stale = +remaining
    if args.prune_baseline:
        path.write_text("".join(f"{key}\n" for key in sorted(kept)))
    elif stale:
        print(f"{BASELINE}:1: {sum(stale.values())} stale entries. Run scripts/lint.sh --baseline design-tokens.")
        failed = True

    path = ROOT / COMPONENT_BASELINE
    over, under, lowered = ratchet(uses, json.loads(path.read_text()))
    for name, line, rule in uses:
        if (name, rule) in over:
            count, allowed = over[(name, rule)]
            print(f"{name}:{line}: {rule}: {count} in this file, {COMPONENT_BASELINE} allows {allowed}. "
                  f"Use {rules[rule]['use']} (the {rules[rule]['component']} row of "
                  "docs/reference/design-system.md#components), or add a design-token-ignore comment "
                  "with a reason, which Alex reviews")
            failed = True
    if args.prune_baseline:
        path.write_text(json.dumps(lowered, indent=2, sort_keys=True) + "\n")
    else:
        for (name, rule), (count, allowed) in sorted(under.items()):
            print(f"{COMPONENT_BASELINE}:1: {name} has {count} {rule} now, not {allowed}. Lower the baseline "
                  "in this PR: run scripts/lint.sh --baseline design-tokens.")
            failed = True
    return int(failed)

if __name__ == "__main__":
    raise SystemExit(main())
