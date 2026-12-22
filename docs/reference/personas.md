---
diataxis: reference
title: Move persona instructions to a skill
description: Keep old persona files and reuse their instructions in new sessions.
---

# Move persona instructions to a skill

Agent Loops retired session personas. A new session uses the runtime and settings
you choose or the defaults for that session. Agent Loops keeps existing persona
files in `~/.agents/personas/` and in a project's `.agents/personas/`. You can
still open sessions that started with a persona.

1. Open the persona file in your editor.
2. In **Agent Configuration ▸ Skills**, create a skill with a name that describes
   the task. Use personal settings for a skill you use across projects, or
   Project Settings for a skill you share with that project.
3. Give the skill a short description of when to use it. Copy the instructions
   below the persona's front matter into the body of the new `SKILL.md`.
4. Ask for the skill by name in your next session. Set runtime, model and
   permissions in New Session if the task needs specific settings.

See [Share skills across agents](../how-to/share-skills-across-agents.md) for
the skill locations and how they reach each runtime.
