#!/usr/bin/env python3
"""
Analyze requirement scenario coverage by tests.

The analyzer uses the shared ``spec_audit`` module for spec parsing, Go-aware
test header parsing and function-level traceability:

1. Extracts active scenarios from baseline specs and active change specs
   (archived specs are excluded and only used to detect stale references)
2. Maps test/benchmark functions to the scenarios in their own headers
3. Calculates function-level coverage (benchmarks never count as coverage)
4. Fails on spec/header/related integrity errors and on coverage below the
   required threshold
5. Generates a detailed Markdown traceability report
"""

from __future__ import annotations

import argparse
import sys
from pathlib import Path
from typing import Dict, List, Tuple

sys.path.insert(0, str(Path(__file__).resolve().parent))
from spec_audit import (  # noqa: E402
    Issue,
    Scenario,
    SpecAudit,
    TestAudit,
    TestFunction,
    audit_specs,
    audit_tests,
    validate_root,
)

ROOT = Path(__file__).resolve().parent.parent

REPORT_REF_EMPTY = "—"


def _escape_cell(value: str) -> str:
    return value.replace("|", "\\|").replace("\n", " ")


def _format_refs(functions: List[TestFunction]) -> str:
    if not functions:
        return REPORT_REF_EMPTY
    refs = sorted(
        {f"{function.path}:{function.line} {function.name}" for function in functions}
    )
    return "<br>".join(_escape_cell(ref) for ref in refs)


class ScenarioCoverageAnalyzer:
    def __init__(self, root_dir: str):
        self.root_dir = Path(root_dir).resolve()
        self.spec_audit: SpecAudit = audit_specs(self.root_dir)
        self.test_audit: TestAudit = audit_tests(self.root_dir, self.spec_audit)

        self.scenario_to_tests: Dict[str, Dict[str, List[TestFunction]]] = {
            scenario_id: {"unit": [], "integration": [], "benchmarks": []}
            for scenario_id in self.spec_audit.scenarios
        }
        self.test_to_scenarios: Dict[str, Tuple[str, ...]] = {}
        self._build_traceability()

    @property
    def errors(self) -> List[Issue]:
        return [*self.spec_audit.errors, *self.test_audit.errors]

    @property
    def advisories(self) -> List[Issue]:
        return list(self.spec_audit.advisories)

    def _build_traceability(self) -> None:
        for function in self.test_audit.functions:
            if function.kind == "benchmark":
                for scenario_id in function.scenarios:
                    self.scenario_to_tests[scenario_id]["benchmarks"].append(function)
                continue

            self.test_to_scenarios[f"{function.path}:{function.line}"] = function.scenarios
            for scenario_id in function.scenarios:
                self.scenario_to_tests[scenario_id][function.test_type].append(function)

    def run_analysis(self) -> None:
        """Compatibility no-op: audits run during __init__."""
        return None

    def calculate_coverage(self) -> Tuple[int, int, float]:
        """Return (total scenarios, covered scenarios, coverage percentage)."""
        total = len(self.spec_audit.scenarios)
        covered = sum(
            1
            for tests in self.scenario_to_tests.values()
            if tests["unit"] or tests["integration"]
        )
        coverage_pct = (covered / total * 100.0) if total else 0.0
        return total, covered, coverage_pct

    def _domain_rows(self) -> List[Tuple[str, str, int, int, float]]:
        scenarios_by_domain: Dict[str, List[Scenario]] = {}
        for scenario in self.spec_audit.scenarios.values():
            scenarios_by_domain.setdefault(scenario.domain, []).append(scenario)

        rows: List[Tuple[str, str, int, int, float]] = []
        for domain in sorted(scenarios_by_domain):
            scenarios = scenarios_by_domain[domain]
            total = len(scenarios)
            covered = sum(
                1
                for scenario in scenarios
                if self.scenario_to_tests[scenario.id]["unit"]
                or self.scenario_to_tests[scenario.id]["integration"]
            )
            pct = (covered / total * 100.0) if total else 0.0
            rows.append((domain, scenarios[0].short_code, total, covered, pct))
        return rows

    def _errors_section(self) -> List[str]:
        lines = ["## Errors", ""]
        if not self.errors:
            lines.append("No integrity or metadata errors.")
            lines.append("")
            return lines
        lines.extend(f"- `{_escape_cell(issue.format())}`" for issue in self.errors)
        lines.append("")
        return lines

    def _advisories_section(self) -> List[str]:
        lines = ["## Advisories", ""]
        if not self.advisories:
            lines.append("No advisories.")
            lines.append("")
            return lines
        lines.extend(
            f"- `{_escape_cell(issue.format())}`" for issue in self.advisories
        )
        lines.append("")
        return lines

    def _per_domain_section(self) -> List[str]:
        lines = [
            "## Per-Domain Coverage",
            "",
            "| Domain | Short Code | Total | Covered | Coverage | Uncovered |",
            "|--------|------------|-------|---------|----------|-----------|",
        ]
        for domain, short_code, total, covered, pct in self._domain_rows():
            lines.append(
                f"| {_escape_cell(domain)} | {short_code} | {total} | {covered} | "
                f"{pct:.3f}% | {total - covered} |"
            )
        lines.append("")
        return lines

    def _matrix_section(self, detailed: bool) -> List[str]:
        lines = [
            "## Function-Level Scenario Traceability Matrix",
            "",
            "Unit and integration references are non-benchmark `Test*` functions. "
            "Benchmarks are shown separately and never count toward coverage.",
            "",
            "| Scenario | Title | Source | Status | Unit Tests | Integration Tests | Benchmarks |",
            "|----------|-------|--------|--------|------------|-------------------|------------|",
        ]

        def scenario_sort_key(scenario: Scenario) -> Tuple[str, int, str]:
            return (scenario.short_code, scenario.number, scenario.id)

        for scenario in sorted(
            self.spec_audit.scenarios.values(), key=scenario_sort_key
        ):
            tests = self.scenario_to_tests[scenario.id]
            covered = bool(tests["unit"] or tests["integration"])
            status = "covered" if covered else "UNCOVERED"
            lines.append(
                f"| {scenario.id} | {_escape_cell(scenario.title)} | "
                f"{scenario.source} | {status} | {_format_refs(tests['unit'])} | "
                f"{_format_refs(tests['integration'])} | "
                f"{_format_refs(tests['benchmarks'])} |"
            )
        lines.append("")

        if detailed:
            lines.extend(
                [
                    "## Test and Benchmark Functions",
                    "",
                    "| Location | Function | Kind | Class | Scenarios |",
                    "|----------|----------|------|-------|-----------|",
                ]
            )
            for function in sorted(
                self.test_audit.functions, key=lambda item: (item.path, item.line)
            ):
                refs = ", ".join(function.scenarios) if function.scenarios else "—"
                lines.append(
                    f"| {function.path}:{function.line} | {function.name} | "
                    f"{function.kind} | {function.test_type} | {refs} |"
                )
            lines.append("")
        return lines

    def generate_report(self, detailed: bool = False) -> str:
        total, covered, coverage_pct = self.calculate_coverage()
        uncovered = total - covered
        report: List[str] = [
            "# Requirement Scenario Coverage Report",
            "",
            "## Summary",
            "",
            f"- **Total scenarios:** {total}",
            f"- **Covered scenarios:** {covered}",
            f"- **Uncovered scenarios:** {uncovered}",
            f"- **Coverage:** {coverage_pct:.3f}%",
            f"- **Spec integrity / metadata errors:** {len(self.errors)}",
            f"- **Advisories:** {len(self.advisories)}",
            f"- **Test functions:** {sum(1 for f in self.test_audit.functions if f.kind == 'test')}",
            f"- **Benchmark functions:** {sum(1 for f in self.test_audit.functions if f.kind == 'benchmark')}",
            "",
        ]
        report.extend(self._errors_section())
        report.extend(self._advisories_section())
        report.extend(self._per_domain_section())
        report.extend(self._matrix_section(detailed))
        return "\n".join(report)


def main() -> int:
    parser = argparse.ArgumentParser(
        description="Analyze requirement scenario coverage by tests"
    )
    parser.add_argument(
        "--detailed",
        "-d",
        action="store_true",
        help="Include the function-level test/benchmark index in the report",
    )
    parser.add_argument(
        "--coverage-only",
        "-c",
        action="store_true",
        help="Output only coverage as a decimal with 3 decimal places (e.g. 0.639)",
    )
    parser.add_argument(
        "--output", "-o", type=str, help="Output file (default: stdout)"
    )
    parser.add_argument(
        "--root",
        type=str,
        default=str(ROOT),
        help="Project root directory (default: repository root)",
    )
    parser.add_argument(
        "--min-coverage",
        type=float,
        default=100.0,
        help="Minimum required coverage percentage (default: 100.0)",
    )

    args = parser.parse_args()
    if not 0.0 <= args.min_coverage <= 100.0:
        parser.error("--min-coverage must be between 0 and 100")

    root = Path(args.root).resolve()
    root_issue = validate_root(root)
    if root_issue is not None:
        print(root_issue.format(), file=sys.stderr)
        return 1

    analyzer = ScenarioCoverageAnalyzer(str(root))
    total, covered, coverage_pct = analyzer.calculate_coverage()
    coverage_ratio = (covered / total) if total else 0.0

    if args.coverage_only:
        output = f"{coverage_ratio:.3f}"
    else:
        output = analyzer.generate_report(detailed=args.detailed)

    if args.output:
        with open(args.output, "w", encoding="utf-8") as handle:
            handle.write(output)
        if not args.coverage_only:
            print(f"Report written to {args.output}", file=sys.stderr)
    else:
        print(output)

    for issue in analyzer.errors:
        print(issue.format(), file=sys.stderr)

    below_threshold = coverage_pct + 1e-9 < args.min_coverage
    if below_threshold:
        print(
            f"ERROR: Spec coverage {coverage_pct:.3f}% is below required "
            f"{args.min_coverage:.3f}%",
            file=sys.stderr,
        )
    if analyzer.errors:
        print(
            f"ERROR: {len(analyzer.errors)} spec/header/related metadata error(s) found",
            file=sys.stderr,
        )

    return 1 if analyzer.errors or below_threshold else 0


if __name__ == "__main__":
    raise SystemExit(main())
