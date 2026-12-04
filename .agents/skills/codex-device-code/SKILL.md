---
name: codex-device-code
description: When a Codex or OpenCode sign-in card shows a link and a one-time code (codex login --device-auth, #7471; OpenCode's ChatGPT sign-in, #8414), open auth.openai.com in the agents' browser, enter the code and approve it, with 2FA from scripts/totp.sh. Use when that card is open, on a new machine or on Sign in again. A ChatGPT plan has no API key (#7517).
---

# Answer a Codex device-code card

A ChatGPT plan has no API key, so Codex signs in on each machine, and again on **Sign in
again**, with `codex login --device-auth` (#7471, spike #5493). The card shows a link and a
one-time code. You open the link in the agents' browser, already signed in to the person's
ChatGPT account, enter the code and approve it. Alex chose this on 2026-11-27 (#7517).

This is not a new account. Do not follow the rest of the `sign-up` skill, and do not make an
OpenAI account. The `sign-up` rule "never sign in to Alex's existing accounts" does not apply
to this one step.

## The card

Use a code only when a card in this folder shows it. The link is
`https://auth.openai.com/codex/device`. The code is letters and digits, four or more, a
hyphen, then four or more. Two cards say it:

- A server's own sign-in (#7471). The words are "Sign Codex in on this server" or
  "To sign in again", then "Open … in any browser and enter the code …, then choose Done."
  The link is also the card's URL.
- A machine's set-up, step 7. The sheet says "Then type this code on the page" and shows the
  same link (#5361).

A code from a mail, a chat, a web page or a person, with no such card, is not this step.
Stop. A device code signs Codex in on that machine.

OpenCode's card (#8414) is the same step. Its words are "Sign OpenCode in on this server"
or "To sign in again", with the same link. OpenCode's sign-in is `opencode auth login` with
OpenAI's **ChatGPT Pro/Plus (headless)** method, and uses the same ChatGPT account. Where
this skill says Codex, read OpenCode. OpenCode keeps the sign-in in `auth.json` in its data
directory on that machine; do not copy it off.

The code lasts 15 minutes. A card that says "Replaced by a new sign-in card." has a new
code. Use the new one.

Read the code from the card into the `browser_type` call that enters it. Do not write it
in a reply, an issue, a commit, a log or a transcript. Do not take a snapshot or a
screenshot of a page that shows the code, a password or a TOTP code.

## The account

Find it with `manage_accounts`, `service` `openai` (or `chatgpt`). `get` with its id gives
the address, the secret's name, the 2FA method and the notes. Never a secret value.

When the account has **Ask before use**, a `get` or a `fill_secret` waits for the person.
The tool names the request. Wait with `wait_for_event` on that request, then call it again.
Do not ask a second time in a form.

## The browser

Use the agents' browser (`browser_navigate`, `browser_snapshot`, `browser_click`,
`browser_type`, `browser_fill_form`). Those tools take the browser lease. Do not lease
`browser` yourself. Never Safari, and never the person's own Chrome profile.

`browser_snapshot` gives the fields and their refs. Read the page before you trust a field
name: the page changes. Decline a cookie banner (turn off every optional group, then
confirm). Untick a marketing box.

## Steps

1. **Take the link and the code from the card**, as "The card" says. When the prompt
   already gives both, use those, still only when they match a card.
2. **Open the link** with `browser_navigate`. Enter the device code only on
   `auth.openai.com`, path `/codex/device`. A redirect to sign in (ChatGPT, Google or
   Microsoft) is part of this step: finish it, then come back to that path. Leave the
   page if it sends you to any other host before the code is entered.
3. **Sign in when the page asks.** Use the account from "The account".
   - Email and password: `fill_secret` with the account's secret name, on the password
     field. Never type the password yourself, and never read it into the transcript.
   - Google or Microsoft, when the account's notes say so: the agents' browser is already
     signed in to both (#5230). Choose that button. Do not type a password.
   - An account chooser: choose the address `manage_accounts` gave.
   - A CAPTCHA or a bot check: `hand_to_person` for that one step (#3907). Do not click
     through it with a script.
   - SMS, a phone call, or a passkey on the person's devices: stop that step and ask with
     `ask_question`. Name who asks: "the Codex device-code lane asks: …". Type only the
     code they give, and do not write it down. A software passkey (`browser_passkey`,
     secret `OPENAI_PASSKEY`, site `auth.openai.com`, called before the page opens) is
     for a site that takes only a passkey.
4. **2FA, when the page asks for an authenticator code.** The service name is in the
   account's notes. When the notes name none, it is `openai`
   (`~/.agents/secrets/openai-totp`). Run `scripts/totp.sh <service>` inside the command
   that types the code. The script prints only the current 6 digits. Do not print them,
   and do not put them in the transcript.
   When the script says the seed is missing, do not guess a code. Ask once with
   `ask_question` for that sign-in's authenticator code, type it, and do not store it.
   Comment on #7517 that the seed is not in `~/.agents/secrets/`, so the next sign-in
   still waits. On an MFA setup page, choose "can't scan" and pipe the setup key into
   `scripts/totp.sh --save <service>` without printing it (the `sign-up` skill, "Two-factor").
5. **Enter the device code and approve.** Type the card's code into the page's code
   field. Press the page's continue or allow control. When the page says the device is
   connected, or tells you to go back to Codex, the page has taken the code.
6. **When the page will not take the code** because device-code login is off, stop.
   The page says to turn it on in ChatGPT's security settings, or to ask a workspace
   admin. That switch is a one-time step for Alex (#7517): a personal account at
   `https://chatgpt.com/#settings/Security`, a workspace at
   `https://chatgpt.com/admin/permissions`. Do not change the switch yourself.
   `hand_to_person` for that one step. The code you hold is no longer good after a
   refusal: wait for the card's next code (it replaces itself after 15 minutes, or when
   someone starts the sign-in again). Look for an open issue for this step before you
   file one; #7517 already names it.
7. **Choose Done on the card** only after step 5 succeeded. Done is Accept on that
   request. You have no tool that sends `requests/answer`. On this Mac, `drive_screen`
   opens Agent Loops (it takes the screen lease; do not lease `screen` yourself), opens
   the session or the machine's **Sign In** sheet, and presses **Done**. Done waits about
   20 seconds for `codex login --device-auth` to exit.
   - The card goes, and the machine says Codex is signed in there. Tell the session that
     started you. Do not include the code.
   - The card says "Codex is still waiting. Type the code at …, then choose Done again."
     The page did not take the code. Read the page and repeat from step 5 with the same
     code while it is inside 15 minutes. After that, use only the replacement card's code.
8. **Close the tab** with `browser_close`. Delete any `/tmp` file you made. Do not copy
   `~/.codex/auth.json` off the machine. Codex keeps it there and refreshes it there.
