#!/usr/bin/env python3
"""
Enforce the Gherkin header convention from docs/project.md: every
``func Test*`` / ``func Benchmark*`` under internal/, cmd/ and test/ MUST be
preceded by a block-comment header containing exactly one ``Scenario:``
marker, Gherkin ``When``/``Then`` steps and a ``Related spec scenarios:``
line with valid active scenario codes.

Exit code 1 when any spec integrity, header or related-reference error exists.
Files under mock/ and third_party/ are skipped. Helper-only files with no test
or benchmark functions are valid.
"""

from __future__ import annotations

import argparse
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from spec_audit import audit_repository, validate_root  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent


def main() -> int:
    parser = argparse.ArgumentParser(
        description="Validate Gherkin headers and Related spec scenario metadata"
    )
    parser.add_argument(
        "--root",
        type=str,
        default=str(ROOT),
        help="Project root directory (default: repository root)",
    )
    args = parser.parse_args()

    root = Path(args.root).resolve()
    root_issue = validate_root(root)
    if root_issue is not None:
        print(root_issue.format(), file=sys.stderr)
        return 1

    audit = audit_repository(root)
    errors = audit.errors
    for issue in errors:
        print(issue.format(), file=sys.stderr)

    if errors:
        print(
            f"\n{len(errors)} spec/header/related metadata error(s) found.",
            file=sys.stderr,
        )
        return 1

    functions = len(audit.tests.functions)
    print(
        f"All {functions} test/benchmark function(s) carry valid Gherkin "
        "Scenario: and Related spec scenarios: headers.",
        file=sys.stderr,
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
