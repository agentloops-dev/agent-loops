#!/usr/bin/env python3
"""Make Go/internal/modelprices/prices.json from LiteLLM's model price table (#5524).

The table is LiteLLM's model_prices_and_context_window.json (MIT, Copyright (c) 2023 Berri AI),
at the commit COMMIT below. This script keeps only the chat models of the providers whose
runtimes report tokens and no price (OpenAI for Codex and Copilot, Anthropic, Google, xAI,
Mistral and DeepSeek for OpenCode and Copilot), and only four prices a model, in US dollars a
million tokens: input, output, cache read and cache write. That is about 1% of the file.

Run with no argument to download the pinned commit, or give a path to a copy:

    scripts/model-prices.py [model_prices_and_context_window.json]

To move to a newer table, change COMMIT, run it, and commit both files.
"""
import json
import os
import sys
import tempfile
import urllib.request

COMMIT = "46c9d8f53be5219d417ac6e1b9b36046d4997951"  # BerriAI/litellm main, 2026-12-05
SOURCE = f"https://raw.githubusercontent.com/BerriAI/litellm/{COMMIT}/model_prices_and_context_window.json"
PROVIDERS = {"openai", "anthropic", "gemini", "xai", "mistral", "deepseek"}
MODES = {"chat", "responses"}
OUT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "Go", "internal", "modelprices", "prices.json")


def per_million(v):
    if not isinstance(v, (int, float)) or v < 0:
        return None
    return round(v * 1_000_000, 6)


def trim(table):
    models = {}
    for key, entry in table.items():
        if not isinstance(entry, dict) or entry.get("litellm_provider") not in PROVIDERS:
            continue
        if entry.get("mode") not in MODES:
            continue
        i, o = per_million(entry.get("input_cost_per_token")), per_million(entry.get("output_cost_per_token"))
        if i is None or o is None or (i == 0 and o == 0):
            continue
        # "xai/grok-4" and "gemini/gemini-2.5-pro": the model's own name, as a runtime says it.
        name = key.split("/")[-1].lower()
        price = {"input": i, "output": o}
        cr = per_million(entry.get("cache_read_input_token_cost"))
        cw = per_million(entry.get("cache_creation_input_token_cost"))
        if cr is not None:
            price["cacheRead"] = cr
        if cw is not None:
            price["cacheWrite"] = cw
        # The provider's own entry wins over another provider's copy of the same name.
        if name in models and "/" in key:
            continue
        models[name] = price
    return {
        "source": f"LiteLLM model_prices_and_context_window.json at {COMMIT}",
        "licence": "MIT, Copyright (c) 2023 Berri AI",
        "unit": "US dollars a million tokens",
        "models": dict(sorted(models.items())),
    }


def main():
    if len(sys.argv) > 1:
        with open(sys.argv[1], encoding="utf-8") as f:
            table = json.load(f)
    else:
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "prices.json")
            urllib.request.urlretrieve(SOURCE, path)
            with open(path, encoding="utf-8") as f:
                table = json.load(f)
    out = trim(table)
    with open(OUT, "w", encoding="utf-8") as f:
        json.dump(out, f, indent=1, sort_keys=False)
        f.write("\n")
    print(f"{len(out['models'])} models written to {os.path.relpath(OUT)}")


if __name__ == "__main__":
    main()
