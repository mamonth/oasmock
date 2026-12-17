#!/usr/bin/env python3
"""Unit tests for the shared spec/test auditing module."""

from __future__ import annotations

import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import spec_audit  # noqa: E402
from analyze_scenario_coverage import ScenarioCoverageAnalyzer  # noqa: E402


def spec_text(requirements):
    """Build a minimal valid active spec from {requirement: [(id, title)]}."""
    lines = ["# Test Specification", "", "## Requirements", ""]
    for requirement, scenarios in requirements.items():
        lines.extend(
            [
                f"### Requirement: {requirement}",
                "",
                "Requirement description.",
                "",
            ]
        )
        for scenario_id, title in scenarios:
            lines.extend(
                [
                    f"#### Scenario {scenario_id}: {title}",
                    "- **WHEN** something happens",
                    "- **THEN** something is observed",
                    "",
                ]
            )
    return "\n".join(lines) + "\n"


def header_text(
    scenario="Scenario: A thing happens",
    related="Related spec scenarios: RS.CLI.1",
    when="When it is invoked",
    then="Then it works",
    given="Given a precondition",
):
    lines = ["/*", scenario]
    if given:
        lines.append(given)
    lines.extend([when, then, ""])
    if related is not None:
        lines.append(related)
    lines.append("*/")
    return "\n".join(lines)


class TempRepo:
    def __init__(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.root = Path(self._tmp.name)

    def write(self, relative_path, content):
        path = self.root / relative_path
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")
        return path

    def cleanup(self):
        self._tmp.cleanup()


class SpecAuditTestCase(unittest.TestCase):
    def setUp(self):
        self.repo = TempRepo()

    def tearDown(self):
        self.repo.cleanup()

    def write_baseline(self, scenarios=None, text=None):
        if text is None:
            scenarios = scenarios or {"Requirement": [("RS.CLI.1", "First")]}
            text = spec_text(scenarios)
        self.repo.write("openspec/specs/cli/spec.md", text)

    def test_duplicate_scenario_id_is_error(self):
        self.write_baseline()
        self.repo.write(
            "openspec/changes/add-other/specs/cli/spec.md",
            spec_text({"Other": [("RS.CLI.1", "Duplicate")]}),
        )

        audit = spec_audit.audit_specs(self.repo.root)

        self.assertTrue(
            any("duplicate scenario id RS.CLI.1" in issue.message for issue in audit.errors),
            [issue.format() for issue in audit.errors],
        )

    def test_modified_delta_may_repeat_baseline_scenario_id(self):
        self.write_baseline(
            scenarios={"Requirement": [("RS.CLI.1", "First")]}
        )
        self.repo.write(
            "openspec/changes/modify-thing/specs/cli/spec.md",
            "# Spec Delta\n\n"
            "## MODIFIED Requirements\n\n"
            "### Requirement: Requirement\n\n"
            "Requirement description.\n\n"
            "#### Scenario RS.CLI.1: First\n"
            "- **WHEN** something happens\n"
            "- **THEN** something is observed\n\n"
            "## ADDED Requirements\n\n"
            "### Requirement: Added\n\n"
            "Requirement description.\n\n"
            "#### Scenario RS.CLI.2: Second\n"
            "- **WHEN** something happens\n"
            "- **THEN** something is observed\n",
        )

        audit = spec_audit.audit_specs(self.repo.root)

        self.assertEqual(audit.errors, [])
        self.assertEqual(set(audit.scenarios), {"RS.CLI.1", "RS.CLI.2"})
        self.assertEqual(audit.scenarios["RS.CLI.1"].source, "spec")
        self.assertEqual(audit.scenarios["RS.CLI.2"].source, "change")

    def test_malformed_and_dangling_spec_prose_refs_are_errors(self):
        self.write_baseline(
            text=(
                "# cli Specification\n\n## Requirements\n\n"
                "### Requirement: First\n\n"
                "See RS.cli.1 for malformed syntax and RS.CLI.99 for a dangling ref.\n\n"
                "#### Scenario RS.CLI.1: First\n"
                "- **WHEN** x\n- **THEN** y\n"
            )
        )

        audit = spec_audit.audit_specs(self.repo.root)
        messages = [issue.message for issue in audit.errors]

        self.assertTrue(any("malformed scenario reference" in m for m in messages), messages)
        self.assertTrue(any("dangling scenario reference" in m for m in messages), messages)

    def test_malformed_scenario_header_and_requirement_rules_are_errors(self):
        self.write_baseline(
            text=(
                "# cli Specification\n\n## Requirements\n\n"
                "#### Scenario RS.CLI.1: Outside requirement\n"
                "- **WHEN** x\n- **THEN** y\n\n"
                "### Requirement: Empty one\n\n"
                "No scenarios here.\n\n"
                "### Requirement: Empty one\n\n"
                "#### Scenario RS.cli.2: Bad short code and header\n"
                "- **WHEN** x\n- **THEN** y\n\n"
                "### Requirement: Wrong heading level\n\n"
                "### Scenario RS.CLI.3: Wrong heading level scenario\n"
                "- **WHEN** x\n- **THEN** y\n"
            )
        )

        audit = spec_audit.audit_specs(self.repo.root)
        messages = [issue.message for issue in audit.errors]

        self.assertTrue(any("not inside a requirement" in m for m in messages), messages)
        self.assertTrue(any("has no scenarios" in m for m in messages), messages)
        self.assertTrue(any("duplicate requirement title" in m for m in messages), messages)
        self.assertEqual(
            sum("malformed scenario header" in m for m in messages), 2, messages
        )

    def test_domain_short_code_mismatch_is_error(self):
        self.write_baseline(scenarios={"Requirement": [("RS.EXT.1", "Wrong domain")]})

        audit = spec_audit.audit_specs(self.repo.root)

        self.assertTrue(
            any("does not match domain 'cli'" in issue.message for issue in audit.errors),
            [issue.format() for issue in audit.errors],
        )

    def test_unknown_domain_is_error(self):
        self.repo.write(
            "openspec/specs/unknown-domain/spec.md",
            spec_text({"Requirement": [("RS.UNK.1", "Unknown domain")]}),
        )

        audit = spec_audit.audit_specs(self.repo.root)

        self.assertTrue(
            any("unknown spec domain 'unknown-domain'" in issue.message for issue in audit.errors),
            [issue.format() for issue in audit.errors],
        )

    def test_empty_requirement_title_is_reported(self):
        self.write_baseline(
            text=(
                "# cli Specification\n\n## Requirements\n\n"
                "### Requirement:\n\n"
                "No scenarios here.\n"
            )
        )

        audit = spec_audit.audit_specs(self.repo.root)

        self.assertTrue(
            any("requirement heading has an empty title" in issue.message for issue in audit.errors),
            [issue.format() for issue in audit.errors],
        )

    def test_active_change_included_and_archive_excluded(self):
        self.write_baseline(scenarios={"Base": [("RS.CLI.1", "Base scenario")]})
        self.repo.write(
            "openspec/changes/active-change/specs/cli/spec.md",
            spec_text({"Change": [("RS.CLI.2", "Active change scenario")]}),
        )
        self.repo.write(
            "openspec/changes/archive/old-change/specs/cli/spec.md",
            "### Requirement: Old\n#### Scenario RS.CLI.99: Archived scenario\n"
            "- **WHEN** x\n- **THEN** y\n",
        )

        audit = spec_audit.audit_specs(self.repo.root)

        self.assertEqual(set(audit.scenarios), {"RS.CLI.1", "RS.CLI.2"})
        self.assertIn("RS.CLI.99", audit.archived_only)
        self.assertNotIn("RS.CLI.99", audit.scenarios)

    def test_change_directory_containing_archive_word_is_active(self):
        self.write_baseline(scenarios={"Base": [("RS.CLI.1", "Base scenario")]})
        self.repo.write(
            "openspec/changes/archive-import/specs/cli/spec.md",
            spec_text({"Import": [("RS.CLI.2", "Active import scenario")]}),
        )

        audit = spec_audit.audit_specs(self.repo.root)

        self.assertEqual(set(audit.scenarios), {"RS.CLI.1", "RS.CLI.2"})


class TestAuditTestCase(unittest.TestCase):
    def setUp(self):
        self.repo = TempRepo()
        self.repo.write(
            "openspec/specs/cli/spec.md",
            spec_text(
                {
                    "Requirement": [
                        ("RS.CLI.1", "First"),
                        ("RS.CLI.2", "Second"),
                    ]
                }
            ),
        )

    def tearDown(self):
        self.repo.cleanup()

    def write_go_test(self, relative_path, body):
        self.repo.write(relative_path, f"package cli\n\n{body}\n")

    def audit(self):
        specs = spec_audit.audit_specs(self.repo.root)
        tests = spec_audit.audit_tests(self.repo.root, specs)
        return specs, tests

    def test_unknown_test_ref_is_error_and_does_not_count(self):
        self.write_go_test(
            "internal/cli/client_test.go",
            header_text(related="Related spec scenarios: RS.CLI.99")
            + "\nfunc TestThing(t *testing.T) {}\n",
        )

        specs, tests = self.audit()
        analyzer = ScenarioCoverageAnalyzer(str(self.repo.root))

        self.assertTrue(
            any("references unknown scenario RS.CLI.99" in i.message for i in tests.errors),
            [i.format() for i in tests.errors],
        )
        self.assertEqual(tests.functions[0].scenarios, ())
        total, covered, _ = analyzer.calculate_coverage()
        self.assertEqual((total, covered), (2, 0))
        self.assertNotIn("RS.CLI.99", specs.scenarios)
        self.assertNotIn("RS.CLI.99", analyzer.scenario_to_tests)

    def test_archived_only_ref_is_error_and_excluded_from_active(self):
        self.repo.write(
            "openspec/changes/archive/old/specs/yaml-config/spec.md",
            "#### Scenario RS.YAML.1: Old yaml scenario\n- **WHEN** x\n- **THEN** y\n",
        )
        self.write_go_test(
            "internal/cli/client_test.go",
            header_text(related="Related spec scenarios: RS.YAML.1")
            + "\nfunc TestThing(t *testing.T) {}\n",
        )

        specs, tests = self.audit()

        self.assertIn("RS.YAML.1", specs.archived_only)
        self.assertNotIn("RS.YAML.1", specs.scenarios)
        self.assertTrue(
            any("archived-only scenario RS.YAML.1" in i.message for i in tests.errors),
            [i.format() for i in tests.errors],
        )
        self.assertEqual(tests.functions[0].scenarios, ())

    def test_missing_related_line_is_error(self):
        self.write_go_test(
            "internal/cli/client_test.go",
            header_text(related=None) + "\nfunc TestThing(t *testing.T) {}\n",
        )

        _, tests = self.audit()

        self.assertTrue(
            any("missing a 'Related spec scenarios:' line" in i.message for i in tests.errors),
            [i.format() for i in tests.errors],
        )
        self.assertEqual(tests.functions[0].scenarios, ())

    def test_missing_gherkin_markers_are_errors(self):
        self.write_go_test(
            "internal/cli/client_test.go",
            "/*\nNot a scenario\n\nRelated spec scenarios: RS.CLI.1\n*/\n"
            "func TestThing(t *testing.T) {}\n",
        )

        _, tests = self.audit()
        messages = [issue.message for issue in tests.errors]

        self.assertTrue(any("lacks a Gherkin 'Scenario:'" in m for m in messages), messages)
        self.assertTrue(any("missing a 'When' step" in m for m in messages), messages)
        self.assertTrue(any("missing a 'Then' step" in m for m in messages), messages)

    def test_malformed_related_token_keeps_valid_refs(self):
        self.write_go_test(
            "internal/cli/client_test.go",
            header_text(related="Related spec scenarios: RS.CLI.1, RS.CLI.bad")
            + "\nfunc TestThing(t *testing.T) {}\n",
        )

        _, tests = self.audit()

        self.assertTrue(
            any("malformed Related spec scenario token" in i.message for i in tests.errors),
            [i.format() for i in tests.errors],
        )
        self.assertEqual(tests.functions[0].scenarios, ("RS.CLI.1",))

    def test_doc_comment_star_prefixed_header_is_accepted(self):
        self.write_go_test(
            "internal/cli/client_test.go",
            "/**\n"
            " * Scenario: A thing happens\n"
            " * Given a precondition\n"
            " * When it is invoked\n"
            " * Then it works\n"
            " *\n"
            " * Related spec scenarios: RS.CLI.1\n"
            " */\n"
            "func TestThing(t *testing.T) {}\n",
        )

        _, tests = self.audit()

        self.assertEqual(tests.errors, [])
        self.assertEqual(len(tests.functions), 1)
        self.assertEqual(tests.functions[0].scenarios, ("RS.CLI.1",))

    def test_generic_test_function_is_discovered(self):
        self.write_go_test(
            "internal/cli/client_test.go",
            header_text() + "\nfunc TestThing[T any](t *testing.T) {}\n",
        )

        _, tests = self.audit()

        self.assertEqual(tests.errors, [])
        self.assertEqual(len(tests.functions), 1)
        self.assertEqual(tests.functions[0].name, "TestThing")

    def test_orphan_related_line_is_error(self):
        self.write_go_test(
            "internal/cli/client_test.go",
            "// Related spec scenarios: RS.CLI.1\n"
            + header_text()
            + "\nfunc TestThing(t *testing.T) {}\n",
        )

        _, tests = self.audit()

        self.assertTrue(
            any("orphan 'Related spec scenarios:'" in i.message for i in tests.errors),
            [i.format() for i in tests.errors],
        )

    def test_mid_line_block_comment_opener_is_associated(self):
        self.write_go_test(
            "internal/cli/client_test.go",
            "func helper() {\n} " + header_text() + "\nfunc TestThing(t *testing.T) {}\n",
        )

        _, tests = self.audit()

        self.assertEqual(tests.errors, [])
        self.assertEqual(len(tests.functions), 1)
        self.assertEqual(tests.functions[0].scenarios, ("RS.CLI.1",))

    def test_nolint_separated_header_is_associated(self):
        self.write_go_test(
            "internal/cli/client_test.go",
            header_text()
            + "\n\n//nolint:errcheck\n\nfunc TestThing(t *testing.T) {}\n",
        )

        _, tests = self.audit()

        self.assertEqual(tests.errors, [])
        self.assertEqual(tests.functions[0].scenarios, ("RS.CLI.1",))

    def test_code_between_header_and_func_is_detected(self):
        self.write_go_test(
            "internal/cli/client_test.go",
            header_text()
            + "\nvar between = 1\n\nfunc TestThing(t *testing.T) {}\n",
        )

        _, tests = self.audit()

        self.assertTrue(
            any("lacks an adjacent block-comment" in i.message for i in tests.errors),
            [i.format() for i in tests.errors],
        )

    def test_comment_markers_in_strings_raw_strings_and_runes_are_ignored(self):
        self.write_go_test(
            "internal/cli/client_test.go",
            "var s = \"/* not a comment */\"\n"
            "var raw = `// not a comment`\n"
            "var r = '/'\n"
            + header_text(related="Related spec scenarios: RS.CLI.1")
            + "\nfunc TestThing(t *testing.T) {}\n",
        )

        _, tests = self.audit()

        self.assertEqual(tests.errors, [])
        self.assertEqual(tests.functions[0].scenarios, ("RS.CLI.1",))

    def test_benchmark_only_scenario_is_not_covered_but_is_visible(self):
        self.write_go_test(
            "internal/cli/client_test.go",
            header_text(related="Related spec scenarios: RS.CLI.1")
            + "\nfunc BenchmarkThing(b *testing.B) {}\n",
        )

        _, tests = self.audit()
        analyzer = ScenarioCoverageAnalyzer(str(self.repo.root))

        self.assertEqual(tests.errors, [])
        self.assertEqual(tests.functions[0].kind, "benchmark")
        self.assertEqual(tests.functions[0].scenarios, ("RS.CLI.1",))
        self.assertFalse(analyzer.scenario_to_tests["RS.CLI.1"]["unit"])
        self.assertFalse(analyzer.scenario_to_tests["RS.CLI.1"]["integration"])
        self.assertEqual(
            len(analyzer.scenario_to_tests["RS.CLI.1"]["benchmarks"]), 1
        )
        total, covered, _ = analyzer.calculate_coverage()
        self.assertEqual((total, covered), (2, 0))
        report = analyzer.generate_report()
        self.assertIn("BenchmarkThing", report)
        self.assertIn("UNCOVERED", report)

    def test_file_level_vs_function_level_distinction(self):
        self.write_go_test(
            "internal/cli/client_test.go",
            header_text(related="Related spec scenarios: RS.CLI.1")
            + "\nfunc TestThing(t *testing.T) {\n"
            "// Related spec scenarios: RS.CLI.2\n"
            "}\n",
        )

        _, tests = self.audit()
        analyzer = ScenarioCoverageAnalyzer(str(self.repo.root))

        self.assertTrue(
            any("orphan 'Related spec scenarios:'" in i.message for i in tests.errors),
            [i.format() for i in tests.errors],
        )
        self.assertTrue(analyzer.scenario_to_tests["RS.CLI.1"]["unit"])
        self.assertFalse(analyzer.scenario_to_tests["RS.CLI.2"]["unit"])
        self.assertEqual(list(analyzer.test_to_scenarios.values()), [("RS.CLI.1",)])

    def test_helper_only_file_without_functions_is_not_an_error(self):
        self.write_go_test(
            "internal/cli/helpers_test.go",
            "func helperForTests() int { return 1 }\n",
        )

        _, tests = self.audit()

        self.assertEqual(tests.errors, [])
        self.assertEqual(tests.functions, [])

    def test_integration_and_unit_classification(self):
        self.write_go_test(
            "internal/cli/client_test.go",
            header_text() + "\nfunc TestUnit(t *testing.T) {}\n",
        )
        self.write_go_test(
            "test/cli/client_integration_test.go",
            header_text()
            + "\nfunc TestIntegration(t *testing.T) {}\n",
        )

        _, tests = self.audit()
        kinds = {function.name: function.test_type for function in tests.functions}
        analyzer = ScenarioCoverageAnalyzer(str(self.repo.root))

        self.assertEqual(kinds, {"TestUnit": "unit", "TestIntegration": "integration"})
        self.assertEqual(len(analyzer.scenario_to_tests["RS.CLI.1"]["unit"]), 1)
        self.assertEqual(len(analyzer.scenario_to_tests["RS.CLI.1"]["integration"]), 1)

    def test_mock_and_third_party_trees_are_skipped(self):
        self.write_go_test(
            "internal/mock/cli/mock_test.go",
            "func TestMockHelper(t *testing.T) {}\n",
        )
        self.write_go_test(
            "test/third_party/dep/dep_test.go",
            "func TestThirdParty(t *testing.T) {}\n",
        )

        _, tests = self.audit()

        self.assertEqual(tests.errors, [])
        self.assertEqual(tests.functions, [])


class AnalyzerCliTestCase(unittest.TestCase):
    def setUp(self):
        self.repo = TempRepo()
        self.repo.write(
            "openspec/specs/cli/spec.md",
            spec_text(
                {
                    "Requirement": [
                        ("RS.CLI.1", "First"),
                        ("RS.CLI.2", "Second"),
                    ]
                }
            ),
        )
        self.repo.write(
            "internal/cli/client_test.go",
            "package cli\n\n"
            + header_text(related="Related spec scenarios: RS.CLI.1")
            + "\nfunc TestOne(t *testing.T) {}\n",
        )

    def tearDown(self):
        self.repo.cleanup()

    def run_cli(self, *args):
        script = Path(__file__).with_name("analyze_scenario_coverage.py")
        return subprocess.run(
            [sys.executable, str(script), "--root", str(self.repo.root), *args],
            capture_output=True,
            text=True,
            check=False,
        )

    def test_coverage_only_and_min_coverage_exit_codes(self):
        below = self.run_cli("--coverage-only")
        self.assertEqual(below.returncode, 1)
        self.assertEqual(below.stdout.strip(), "0.500")
        self.assertIn("below required", below.stderr)

        satisfied = self.run_cli("--coverage-only", "--min-coverage", "50")
        self.assertEqual(satisfied.returncode, 0)
        self.assertEqual(satisfied.stdout.strip(), "0.500")

    def test_detailed_output_file_and_unknown_ref_failure(self):
        output = self.repo.root / "report.md"
        success = self.run_cli("--detailed", "--output", str(output), "--min-coverage", "50")
        self.assertEqual(success.returncode, 0, success.stderr)
        self.assertIn("Function-Level Scenario Traceability Matrix", output.read_text())

        self.repo.write(
            "internal/cli/bad_test.go",
            "package cli\n\n"
            + header_text(related="Related spec scenarios: RS.CLI.99")
            + "\nfunc TestBad(t *testing.T) {}\n",
        )
        failed = self.run_cli("--coverage-only", "--min-coverage", "0")
        self.assertEqual(failed.returncode, 1)
        self.assertIn("references unknown scenario RS.CLI.99", failed.stderr)

    def test_missing_root_fails_for_all_entrypoints(self):
        missing = self.repo.root / "missing-root"
        analyzer = self.run_cli_with_root(missing, "--coverage-only", "--min-coverage", "0")
        self.assertEqual(analyzer.returncode, 1)
        self.assertIn("project root does not exist", analyzer.stderr)

        for script_name in ("check_test_headers.py", "spec_audit.py"):
            script = Path(__file__).with_name(script_name)
            result = subprocess.run(
                [sys.executable, str(script), "--root", str(missing)],
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(result.returncode, 1, script_name)
            self.assertIn("project root does not exist", result.stderr, script_name)

    def test_spec_audit_cli_succeeds_on_valid_repo(self):
        script = Path(__file__).with_name("spec_audit.py")
        result = subprocess.run(
            [sys.executable, str(script), "--root", str(self.repo.root)],
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("no errors", result.stderr)

    def run_cli_with_root(self, root, *args):
        script = Path(__file__).with_name("analyze_scenario_coverage.py")
        return subprocess.run(
            [sys.executable, str(script), "--root", str(root), *args],
            capture_output=True,
            text=True,
            check=False,
        )


if __name__ == "__main__":
    unittest.main()
