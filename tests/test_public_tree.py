"""Public documentation is explicit; private work products cannot enter the index."""
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


class PublicTreeTests(unittest.TestCase):
    def check(self, name, content, expected):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            subprocess.run(["git", "init", "-q", str(root)], check=True)
            (root / "scripts").mkdir()
            for f in ("verify-public-tree.py", "public_documentation.py"):
                shutil.copyfile(ROOT / "scripts" / f, root / "scripts" / f)
            p = root / name
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_text(content, encoding="utf-8")
            subprocess.run(["git", "add", "--", name], cwd=root, check=True)
            result = subprocess.run([sys.executable, str(root / "scripts/verify-public-tree.py")], cwd=root, capture_output=True)
            self.assertEqual(result.returncode == 0, expected, result.stdout + result.stderr)

    def test_product_documents(self):
        self.check("docs/BACKUP_CENTER.md", "# Backup Center\nSupported migration and process handoff.", True)
        self.check("docs/NATIVE_GATEWAY.md", "# Native Gateway\nLocal integration API and SDK example.", True)
        self.check("docs/RELEASE_NOTES_1.2.3-beta.1.md", "# Release notes", True)

    def test_private_artifacts(self):
        for name in ("docs/notes.md", "docs/migration/STATUS.md", "modules/example/RESUME.md", "private/plan.md", "modules/example/node_modules/pkg/x.js"):
            self.check(name, "private work", False)

    def test_private_content_in_allowed_file(self):
        self.check("docs/BACKUP_CENTER.md", "# Master Plan\nprivate work", False)
        self.check("README.md", r"C:\Temp\RF\runs\example", False)


if __name__ == "__main__":
    unittest.main()
