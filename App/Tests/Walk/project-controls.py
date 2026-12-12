#!/usr/bin/env python3
"""Test a fresh run-app root with the build lease held.

Usage: python3 App/Tests/Walk/project-controls.py /tmp/run-SLUG [SCREENSHOT_DIR]
The caller starts and stops the scratch app with run-app's launch.sh and stop.sh.
"""

import argparse
from pathlib import Path
import subprocess
import sys
import time

SCRIPTS = Path(__file__).resolve().parents[3] / ".agents/skills/run-app/scripts"
sys.path.insert(0, str(SCRIPTS))
from rpc import Client
from walk import Walk

PROJECT = "Control Test"
MEETING = "Planning Meeting"
LINE = "The next milestone is ready."
COMMAND_FIELD = "Find a session, folder, issue, secret or action"
FILE_FIELD = f"Open a file in {PROJECT}"


def perform(walk, command, **args):
    result = walk.call(command, **args)
    if not result.get("ok"):
        raise AssertionError(f"{command} {args}: {result}")
    return result


def meeting(walk, **args):
    perform(walk, "meeting", **args)
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        result = walk.call("meeting", last=True)
        if not result.get("pending"):
            if not result.get("ok"):
                raise AssertionError(result)
            return result
        time.sleep(0.2)
    raise AssertionError("The scratch meeting did not answer")


def open_meeting(walk, root):
    folder = Path(root) / PROJECT
    folder.mkdir()
    subprocess.run(["git", "init", "-q", str(folder)], check=True)
    (folder / "agenda.txt").write_text("Scratch meeting agenda\n")
    client = Client(root)
    try:
        client.call("folders/add", {"folder": folder.as_uri()})
        client.call("preferences/set", {"flag:meeting-mode": True})
    finally:
        client.sock.close()

    made = meeting(walk, script={"folder": str(folder), "sources": ["mic"],
                                  "title": MEETING, "runtimeID": "claude"})
    meeting(walk, meetingID=made["meetingID"], append=[{"source": "mic", "text": LINE}])
    perform(walk, "menu", path=["File", "Open Project…"])
    assert walk.wait(f"{PROJECT}, project,", window="Open Project"), "The scratch project is missing"
    perform(walk, "press", text=f"{PROJECT}, project,", window="Open Project")
    assert walk.wait(MEETING, window=PROJECT), "The meeting session is missing"
    perform(walk, "select", text=MEETING, window=PROJECT)
    assert walk.wait("Panes", window=PROJECT), "The meeting inspector did not open"
    perform(walk, "menu", path=["View", "Hide Inspector"], window=PROJECT)


def screenshot(walk, directory, name):
    if directory:
        result = walk.shot(str(directory / f"mac-{name}.png"), window=PROJECT)
        if not result.get("ok"):
            raise AssertionError(result)


def test_sidebar(walk, _shots):
    def action(command, **args):
        return perform(walk, command, window=PROJECT, **args)

    def sidebar(section="Sessions", shown=True):
        # The rail label is a button. The heading appears only in the sidebar.
        deadline = time.monotonic() + 5
        heading = f"AXHeading · {section} @"
        expected_count = int(shown)
        while time.monotonic() < deadline:
            tree = action("tree")["text"]
            if tree.count(heading) == expected_count:
                return
            time.sleep(0.1)
        raise AssertionError(f"Expected {expected_count} {section} sidebar headings")

    def resize(width):
        frame = action("size", width=width, height=720)["frame"]
        assert frame["width"] == width, f"Could not resize the project window to {width}"

    resize(1250)
    sidebar()
    action("key", key="0", modifiers=["cmd", "option"])
    assert walk.wait("=Inspector", window=PROJECT), "The inspector did not open"
    for width in (1061, 1059, 900):
        resize(width)
        sidebar()
        assert walk.wait("=Inspector", window=PROJECT), f"The inspector disappeared at {width}"

    resize(800)
    sidebar(shown=False)
    assert walk.wait("=Inspector", window=PROJECT), "The inspector disappeared on narrowing"
    action("press", text="Show Sidebar")
    sidebar()
    assert walk.wait("=Inspector", window=PROJECT), "The toolbar docked the sidebar over the inspector"
    action("key", key="s", modifiers=["cmd", "control"])
    sidebar(shown=False)
    action("press", text="tab 2 of 8")
    sidebar("Work")
    action("key", key="1", modifiers=["cmd"])
    sidebar()
    action("press", text="tab 1 of 8")
    sidebar(shown=False)

    resize(860)
    sidebar()
    resize(1250)
    sidebar()
    assert walk.wait("=Inspector", window=PROJECT), "The inspector did not return with the session"
    action("press", text="Hide Sidebar")
    sidebar(shown=False)
    resize(800)
    action("key", key="s", modifiers=["cmd", "control"])
    sidebar()
    resize(1250)
    sidebar(shown=False)
    action("press", text="tab 1 of 8")
    sidebar()
    action("key", key="s", modifiers=["cmd", "control"])
    sidebar(shown=False)
    action("key", key="s", modifiers=["cmd", "control"])
    sidebar()
    action("menu", path=["View", "Hide Inspector"])


def test_command_menu(walk, shots):
    perform(walk, "menu", path=["Go", "Command Menu…"])
    assert walk.wait(COMMAND_FIELD, window=PROJECT), "Go ▸ Command Menu did not open the command menu"
    screenshot(walk, shots, "command-menu")
    perform(walk, "key", key="escape", window=PROJECT)
    assert walk.wait(COMMAND_FIELD, gone=True, window=PROJECT), "Escape did not close the command menu"


def test_file_search(walk, shots):
    perform(walk, "menu", path=["Go", "Open file…"])
    assert walk.wait(FILE_FIELD, window=PROJECT), "Go ▸ Open file did not open file search"
    perform(walk, "set", text=FILE_FIELD, value="agenda", window=PROJECT)
    assert walk.wait("agenda.txt", window=PROJECT), "File search did not find the session's file"
    screenshot(walk, shots, "open-file")
    perform(walk, "key", key="return", window=PROJECT)
    assert walk.wait(FILE_FIELD, gone=True, window=PROJECT), "Choosing the file did not close file search"
    assert walk.wait("agenda.txt", window=PROJECT), "The chosen file did not open in the inspector"

    perform(walk, "menu", path=["Go", "Command Menu…"])
    assert walk.wait(COMMAND_FIELD, window=PROJECT), "The command menu did not reopen"
    perform(walk, "set", text=COMMAND_FIELD, value="Open file", window=PROJECT)
    perform(walk, "key", key="return", window=PROJECT)
    assert walk.wait(FILE_FIELD, window=PROJECT), "The command menu's Open file action did not open file search"
    perform(walk, "key", key="escape", window=PROJECT)
    assert walk.wait(FILE_FIELD, gone=True, window=PROJECT), "Escape did not close file search"


def test_meeting_picker(walk, shots):
    assert walk.wait(LINE, window=PROJECT), "The meeting did not open on its transcript"
    screenshot(walk, shots, "meeting-picker")
    perform(walk, "press", text="=Chat", window=PROJECT)
    assert walk.wait(LINE, gone=True, window=PROJECT), "Chat did not leave the meeting transcript"
    perform(walk, "press", text="=Transcript", window=PROJECT)
    assert walk.wait(LINE, window=PROJECT), "Transcript did not return to the meeting transcript"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root")
    parser.add_argument("screenshots", type=Path, nargs="?")
    args = parser.parse_args()
    walk = Walk(args.root)
    if args.screenshots:
        args.screenshots.mkdir(parents=True, exist_ok=True)
    open_meeting(walk, args.root)
    for test in (test_sidebar, test_meeting_picker, test_command_menu, test_file_search):
        test(walk, args.screenshots)
        print(f"PASS {test.__name__}", flush=True)


if __name__ == "__main__":
    main()
