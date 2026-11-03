#!/usr/bin/env python3
"""Exercise delivery failures without touching Git or the Docker daemon."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


class ShipTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(dir=Path(__file__).resolve().parents[1] / "temp")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        (self.root / "scripts").mkdir()
        (self.root / "fakebin").mkdir()
        shutil.copy2(Path(__file__).with_name("ship.sh"), self.root / "scripts/ship.sh")
        self.stub("git", 'case "$1" in describe) echo test-version;; esac')
        self.stub("go", '[ "${FAIL_GO:-}" != "$1" ]')
        self.stub("docker", 'echo deploy >> "$CALLS"; echo simulated-build; exit "${DEPLOY_EXIT:-0}"')
        self.stub("curl", 'echo health >> "$CALLS"; echo "$HEALTH"')
        self.stub("sleep", ':')
        self.env = dict(os.environ, PATH=str(self.root / "fakebin") + os.pathsep + os.environ["PATH"], CALLS=str(self.root / "calls"), HEALTH="{}")

    def stub(self, name, body):
        path = self.root / "fakebin" / name
        path.write_text("#!/bin/sh\n" + body + "\n")
        path.chmod(0o755)

    def run_ship(self, **env):
        return subprocess.run(["bash", str(self.root / "scripts/ship.sh")], env=self.env | env, capture_output=True, text=True)

    def test_failed_checks_stop_before_deployment(self):
        for step in ["vet", "test"]:
            with self.subTest(step=step):
                result = self.run_ship(FAIL_GO=step)
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertFalse((self.root / "calls").exists())

    def test_build_failure_is_reported_without_polling_old_service(self):
        result = self.run_ship(DEPLOY_EXIT="1", HEALTH='{"ok":true,"version":"old"}')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("simulated-build", result.stderr)
        self.assertEqual((self.root / "calls").read_text(), "deploy\n")

    def test_stale_or_unhealthy_service_is_not_success(self):
        for health in ['{"ok":true,"version":"old"}', '{"ok":false,"version":"test-version"}']:
            with self.subTest(health=health):
                result = self.run_ship(HEALTH=health)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("test-version", result.stderr)

    def test_expected_healthy_version_succeeds(self):
        result = self.run_ship(HEALTH='{"ok":true,"version":"test-version"}')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("deployed:", result.stdout)


if __name__ == "__main__":
    unittest.main()
