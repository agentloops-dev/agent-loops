---
name: agents-sign-up-never-ask-for-credentials
description: Alex 2026-12-23: agents never ask for a credential or account approval; they sign up with agentloops@fastmail.com
metadata:
  type: feedback
---

An agent never asks Alex for a credential or for approval to use an account (no `ask_secret`, no `need_user_help` for it). It makes the agents' own account with agentloops@fastmail.com (agentloops+<provider>@fastmail.com when one exists), saves tokens with `capture_secret` and passwords with `generate_secret`. When an existing account's secret asks before use, it makes a new agent account.

**Why:** Alex: "I'm getting a few asks from agents for credentials. With 40+ integrations this cannot scale." (#10356)

**How to apply:** only SMS to Alex's phone, a passkey or root MFA goes to Alex, by `hand_to_person`. See `.agents/skills/sign-up/SKILL.md`.
