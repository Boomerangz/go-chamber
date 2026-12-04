from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
BLOCK = 'github.com/igorzygin/go-chamber/internal/app/probe.go:'


class CoverageGateTest(unittest.TestCase):
    def run_gate(self, *profiles):
        with tempfile.TemporaryDirectory() as directory:
            paths = []
            for index, profile in enumerate(profiles):
                path = Path(directory) / f'coverage-{index}.out'
                path.write_text(profile, encoding='utf-8')
                paths.append(path)
            return subprocess.run(
                [ROOT / 'scripts' / 'coverage-gate', *paths], cwd=ROOT,
                capture_output=True, text=True, check=False,
            )

    def test_counts_each_statement_once_across_unit_and_browser_profiles(self):
        unit = (
            'mode: atomic\n'
            f'{BLOCK}1.1,1.5 8 3\n'
            f'{BLOCK}2.1,2.5 1 0\n'
            f'{BLOCK}3.1,3.5 1 0\n'
        )
        browser = (
            'mode: atomic\n'
            f'{BLOCK}1.1,1.5 8 4\n'
            f'{BLOCK}2.1,2.5 1 1\n'
            f'{BLOCK}3.1,3.5 1 0\n'
        )
        self.assertEqual(self.run_gate(unit).returncode, 1)
        merged = self.run_gate(unit, browser)
        self.assertEqual(merged.returncode, 0, merged.stdout + merged.stderr)
        self.assertRegex(merged.stdout, r'internal/app\s+90\.0% \(need 90%\)')
        self.assertRegex(merged.stdout, r'TOTAL\s+90\.0% \(need 85%\)')

    def test_refuses_to_pass_when_a_required_profile_has_no_data(self):
        valid = f'mode: atomic\n{BLOCK}1.1,1.5 1 1\n'
        for empty in ('', 'mode: atomic\n'):
            with self.subTest(profile=empty):
                result = self.run_gate(valid, empty)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn('empty coverage profile', result.stderr)

    def test_refuses_inconsistent_statement_counts_for_the_same_block(self):
        result = self.run_gate(
            f'mode: atomic\n{BLOCK}1.1,1.5 9 1\n',
            f'mode: atomic\n{BLOCK}1.1,1.5 8 1\n',
        )
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('inconsistent statement count', result.stderr)
