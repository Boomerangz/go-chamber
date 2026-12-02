import importlib.machinery
import importlib.util
import pathlib
import unittest

source = pathlib.Path(__file__).resolve().parents[1] / "desk-coverage-gate"
loader = importlib.machinery.SourceFileLoader("desk_coverage_gate", str(source))
spec = importlib.util.spec_from_loader(loader.name, loader)
module = importlib.util.module_from_spec(spec)
loader.exec_module(module)


def export(*files):
    """An `llvm-cov export -summary-only` document for (path, lines, covered)."""
    return {
        "data": [
            {
                "files": [
                    {"filename": name, "summary": {"lines": {"count": count, "covered": covered}}}
                    for name, count, covered in files
                ]
            }
        ]
    }


class DeskCoverageGateTest(unittest.TestCase):
    def test_sums_lines_per_module(self):
        rows, ok = module.gate(
            export(
                ("/repo/desk/Sources/ChamberCore/A.swift", 100, 100),
                ("/repo/desk/Sources/ChamberCore/B.swift", 100, 92),
                ("/repo/desk/Sources/ChamberClient/C.swift", 50, 45),
            )
        )
        self.assertTrue(ok)
        self.assertEqual(rows, [("ChamberClient", 90.0, 80, True), ("ChamberCore", 96.0, 95, True)])

    def test_fails_a_module_below_its_threshold(self):
        rows, ok = module.gate(export(("/repo/desk/Sources/ChamberCore/A.swift", 100, 94)))
        self.assertFalse(ok)
        self.assertEqual(rows, [("ChamberCore", 94.0, 95, False)])

    def test_view_models_need_ninety(self):
        rows, ok = module.gate(export(("/repo/desk/Sources/ChamberVM/A.swift", 100, 89)))
        self.assertFalse(ok)
        self.assertEqual(rows[0][2], 90)

    def test_leaves_out_generated_code_tests_and_ui(self):
        rows, ok = module.gate(
            export(
                ("/repo/desk/Sources/ChamberWire/Types.generated.swift", 750, 10),
                ("/repo/desk/Sources/ChamberWire/Support.swift", 80, 78),
                ("/repo/desk/Tests/ChamberCoreTests/T.swift", 10, 0),
                ("/repo/desk/Sources/ChamberUI/View.swift", 300, 0),
                ("/repo/desk/Sources/ChamberPlatform/Keychain.swift", 40, 0),
                ("/repo/desk/Sources/ChamberDesk/main.swift", 20, 0),
                ("/repo/desk/.build/out/DerivedSources/test_entry_point.swift", 7, 4),
            )
        )
        self.assertTrue(ok)
        self.assertEqual(rows, [("ChamberWire", 97.5, 85, True)])

    def test_a_module_the_table_does_not_name_needs_the_default(self):
        rows, _ = module.gate(export(("/repo/desk/Sources/ChamberNew/A.swift", 10, 10)))
        self.assertEqual(rows, [("ChamberNew", 100.0, 85, True)])

    def test_no_measured_code_fails(self):
        rows, ok = module.gate(export(("/repo/desk/Tests/T.swift", 10, 10)))
        self.assertFalse(ok)
        self.assertEqual(rows, [])

    def test_report_names_the_failing_module(self):
        text = module.report([("ChamberCore", 94.0, 95, False), ("ChamberClient", 90.0, 80, True)])
        self.assertIn("FAIL ChamberCore", text)
        self.assertIn("94.0% (need 95%)", text)
        self.assertIn("ok   ChamberClient", text)


if __name__ == "__main__":
    unittest.main()
