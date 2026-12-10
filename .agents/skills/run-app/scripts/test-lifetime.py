"""Exercise scratch teardown with disposable processes and a disposable home on macOS."""

import os
import shutil
import signal
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPTS = Path(__file__).resolve().parent


class ScratchLifetimeTests(unittest.TestCase):
    def exercise(self, archive):
        with tempfile.TemporaryDirectory(prefix="lifetime-test-", dir="/tmp") as directory:
            base = Path(directory)
            checkout = base / "checkout"
            checkout.mkdir()
            home = base / "home"
            home.mkdir()
            record = base / "agent.json"
            record.write_text('{"state":"idle"}')
            with tempfile.TemporaryDirectory(prefix="run-lifetime-", dir="/tmp") as scratch:
                root = Path(scratch)
                lifecycle = root / "lifecycle"
                lifecycle.mkdir()
                for name in ("lifetime.py", "stop-processes.py", "stop.sh"):
                    shutil.copy2(SCRIPTS / name, lifecycle / name)
                daemon = checkout / "agentsd"
                neighbor = home / "agentsd"
                # macOS ps reports the executable path as well as argv. Build a real
                # fixture executable so process identification matches a scratch host.
                subprocess.run(["cc", "-x", "c", "-o", neighbor, "-"], check=True, text=True,
                               input='#include <unistd.h>\n'
                                     'int main(void) { write(1, "r", 1); for (;;) pause(); }\n')
                shutil.copy(neighbor, daemon)
                with subprocess.Popen([daemon], cwd=checkout, stdout=subprocess.PIPE,
                                      env={**os.environ, "AGENTS_ROOT": str(root)}) as owned:
                    with subprocess.Popen([neighbor], cwd=home, stdout=subprocess.PIPE,
                                          env={**os.environ, "AGENTS_ROOT": f"{root}-other"}) as other:
                        try:
                            self.assertEqual(owned.stdout.read(1), b"r")
                            self.assertEqual(other.stdout.read(1), b"r")
                            # A stale PID file must never stop the adjacent scratch process.
                            (root / "daemon.lock").write_text(str(other.pid))
                            launcher = subprocess.Popen([sys.executable, "-c", "pass"])
                            launcher.wait()
                            with subprocess.Popen(
                                [sys.executable, lifecycle / "lifetime.py", root, checkout,
                                 record, str(launcher.pid)],
                                cwd="/",
                                env={**os.environ, "HOME": str(home)},
                                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
                            ) as monitor:
                                try:
                                    if archive:
                                        pending = record.with_suffix(".new")
                                        pending.write_text('{"state":"archived"}')
                                        pending.replace(record)
                                    else:
                                        shutil.rmtree(checkout)
                                    output, _ = monitor.communicate(timeout=15)
                                    self.assertEqual(monitor.returncode, 0, output)
                                    self.assertIn("clean", output)
                                finally:
                                    if monitor.poll() is None:
                                        monitor.kill()
                            self.assertEqual(owned.wait(timeout=2), -signal.SIGTERM)
                            self.assertIsNone(other.poll())
                            self.assertFalse(root.exists())
                            self.assertEqual(checkout.exists(), archive)
                        finally:
                            for process in (owned, other):
                                if process.poll() is None:
                                    process.kill()

    def test_archived_session(self):
        self.exercise(archive=True)

    def test_removed_checkout(self):
        self.exercise(archive=False)


if __name__ == "__main__":
    unittest.main()
