import importlib.machinery
import importlib.util
import io
import pathlib
import subprocess
import tempfile
import unittest
from contextlib import redirect_stderr

source = pathlib.Path(__file__).resolve().parents[1] / "web-stamp"
loader = importlib.machinery.SourceFileLoader("web_stamp", str(source))
spec = importlib.util.spec_from_loader(loader.name, loader)
module = importlib.util.module_from_spec(spec)
loader.exec_module(module)


class WebStampTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = pathlib.Path(self.tmp.name)
        subprocess.run(["git", "init", "-q", str(self.root)], check=True)
        self.put("web/src/app.ts", "export const a = 1\n")
        self.put("internal/wire/testdata/session.json", "{}\n")
        self.put("e2e/tests/chat.spec.ts", "test('x', () => {})\n")
        self.put(".gitignore", "web/node_modules/\n")

    def tearDown(self):
        self.tmp.cleanup()

    def put(self, name, text):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)

    def run_stamp(self, command):
        err = io.StringIO()
        with redirect_stderr(err):
            code = module.main([command, "--root", str(self.root)])
        return code, err.getvalue()

    def test_verify_passes_right_after_write(self):
        self.assertEqual(self.run_stamp("write")[0], 0)
        self.assertEqual(self.run_stamp("verify")[0], 0)

    def test_missing_stamp_fails_and_names_the_fix(self):
        code, err = self.run_stamp("verify")
        self.assertEqual(code, 1)
        self.assertIn("make check-web", err)

    def test_changed_web_source_fails(self):
        self.run_stamp("write")
        self.put("web/src/app.ts", "export const a = 2\n")
        code, err = self.run_stamp("verify")
        self.assertEqual(code, 1)
        self.assertIn("make check-web", err)

    def test_changed_wire_golden_fails(self):
        self.run_stamp("write")
        self.put("internal/wire/testdata/session.json", '{"id":"s1"}\n')
        self.assertEqual(self.run_stamp("verify")[0], 1)

    def test_new_untracked_spec_fails(self):
        self.run_stamp("write")
        self.put("e2e/tests/new.spec.ts", "test('y', () => {})\n")
        self.assertEqual(self.run_stamp("verify")[0], 1)

    def test_renamed_file_fails(self):
        self.run_stamp("write")
        (self.root / "web/src/app.ts").rename(self.root / "web/src/main.ts")
        self.assertEqual(self.run_stamp("verify")[0], 1)

    def test_ignored_and_unrelated_files_do_not_count(self):
        self.run_stamp("write")
        self.put("web/node_modules/pkg/index.js", "module.exports = 1\n")
        self.put("internal/app/manager.go", "package app\n")
        self.assertEqual(self.run_stamp("verify")[0], 0)

    def test_stamp_does_not_hash_itself(self):
        self.run_stamp("write")
        first = (self.root / module.STAMP).read_text()
        self.run_stamp("write")
        self.assertEqual((self.root / module.STAMP).read_text(), first)


if __name__ == "__main__":
    unittest.main()
