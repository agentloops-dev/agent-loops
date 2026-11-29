#!/usr/bin/env python3
"""Check Swift and web design token use (#7643)."""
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
}
CSS = {
    "radius": r"(?<![\w-])border-radius\s*:\s*([^;{}]+)",
    "type-step": r"(?<![\w-])font-size\s*:\s*([^;{}]+)",
    "shadow": r"(?<![\w-])box-shadow\s*:\s*([^;{}]+)",
    "gradient": r"\b(?:[\w-]+-)?gradient\s*\(",
}
INLINE_STYLE = {"inline-style": r"(?<![\w:-])style\s*=\s*\{\s*\{"}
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
        if rule == "alert" and path == "App/Sources/HeldAlert.swift":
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
    for name in sorted(set(paths.split("\0"))):
        path = ROOT / name
        if path.suffix in {".swift", ".css", ".jsx", ".tsx"} and path.is_file():
            for line, rule, key in sorted(findings(name, path.read_text(), shadows)):
                yield name, line, rule, key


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
    """) == list(SWIFT)
    assert rules(swift, """
        RoundedRectangle(cornerRadius: Paper.Radius.code)
        .paperShadow(.floating)
        // .shadow(radius: 9)
        let example = ".font(.system(size: 8))"
        .shadow(radius: 1) // design-token-ignore shadow: This is a focus ring.
    """) == []
    assert rules(swift, ".shadow(radius: 1) // design-token-ignore shadow: ") == ["shadow"]
    assert rules("App/Sources/HeldAlert.swift", '.alert("Title") {}') == []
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

    path = ROOT / BASELINE
    remaining = Counter(path.read_text().splitlines())
    kept = []
    failed = False
    for name, line, rule, key in scan():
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
    return int(failed)


if __name__ == "__main__":
    raise SystemExit(main())
