#!/usr/bin/env python3
"""Shared spec and Go test metadata auditing for OASMock.

This module is the single source of truth for parsing OpenSpec requirement
scenarios and Go test/benchmark Gherkin headers.
``check_test_headers.py`` and ``analyze_scenario_coverage.py`` use it, and
``python3 scripts/spec_audit.py [--root DIR]`` runs the full audit directly.
"""

from __future__ import annotations

import argparse
import re
import sys
from dataclasses import dataclass, field
from pathlib import Path
from typing import Dict, List, Optional, Sequence, Set, Tuple

# Active spec domain -> scenario short code (source of truth).
DOMAIN_SHORT_CODES: Dict[str, str] = {
    "asyncapi-loader": "AAL",
    "asyncapi-management": "AMG",
    "asyncapi-protocols": "ASP",
    "asyncapi-templating": "ATM",
    "cli": "CLI",
    "event-driver": "EVT",
    "extensions": "EXT",
    "json-rpc": "JRP",
    "management-api": "MAPI",
    "mock-server-core": "MSC",
    "signalr-hub-runtime": "SHR",
    "tls-serving": "TLS",
    "ws-keepalive": "WSK",
    "yaml-config": "YAML",
}

SCENARIO_HEADER_RE = re.compile(
    r"^#### Scenario (RS\.(?P<short>[A-Z]{3,4})\.(?P<number>[1-9][0-9]*)): (?P<title>\S.*)$"
)
REQUIREMENT_HEADER_RE = re.compile(r"^### Requirement:[ \t]*(?P<title>.*)$")
SCENARIO_ID_RE = re.compile(r"^RS\.(?P<short>[A-Z]{3,4})\.(?P<number>[1-9][0-9]*)$")
ARCHIVED_SCENARIO_RE = re.compile(r"RS\.[A-Z]{3,4}\.[0-9]+")
PROSE_REF_RE = re.compile(r"(?<![A-Za-z0-9_])RS\.[A-Za-z0-9_.*-]*")

TEST_FUNC_RE = re.compile(
    r"^[ \t]*func[ \t]+(?P<name>(?:Test|Benchmark)\w*)"
    r"[ \t]*(?:\[[^\]\n]*\])?[ \t]*\(",
    re.MULTILINE,
)
SCENARIO_MARKER_RE = re.compile(r"^\s*Scenario:")
RELATED_MARKER_RE = re.compile(r"^\s*Related spec scenarios:")
WHEN_RE = re.compile(r"^\s*When\b")
THEN_RE = re.compile(r"^\s*Then\b")


@dataclass(frozen=True)
class Issue:
    """A single audit diagnostic."""

    message: str
    path: Optional[str] = None
    line: Optional[int] = None

    def format(self) -> str:
        if self.path and self.line:
            return f"{self.path}:{self.line}: {self.message}"
        if self.path:
            return f"{self.path}: {self.message}"
        return self.message


@dataclass(frozen=True)
class Scenario:
    """An active OpenSpec scenario."""

    id: str
    title: str
    domain: str
    short_code: str
    number: int
    source: str  # "spec" or "change"
    path: str
    line: int
    requirement: str


@dataclass
class SpecAudit:
    root: Path
    scenarios: Dict[str, Scenario] = field(default_factory=dict)
    archived_only: Set[str] = field(default_factory=set)
    errors: List[Issue] = field(default_factory=list)
    advisories: List[Issue] = field(default_factory=list)
    spec_files: List[str] = field(default_factory=list)

    @property
    def active_ids(self) -> Set[str]:
        return set(self.scenarios)


@dataclass(frozen=True)
class TestFunction:
    """A Test* or Benchmark* function discovered in a Go test file."""

    path: str
    line: int
    name: str
    kind: str  # "test" or "benchmark"
    test_type: str  # "unit" or "integration"
    scenarios: Tuple[str, ...]


@dataclass
class TestAudit:
    root: Path
    functions: List[TestFunction] = field(default_factory=list)
    errors: List[Issue] = field(default_factory=list)
    test_files: List[str] = field(default_factory=list)


@dataclass
class RepositoryAudit:
    root: Path
    specs: SpecAudit
    tests: TestAudit

    @property
    def errors(self) -> List[Issue]:
        return [*self.specs.errors, *self.tests.errors]

    @property
    def advisories(self) -> List[Issue]:
        return list(self.specs.advisories)


@dataclass(frozen=True)
class GoComment:
    start: int
    end: int
    line: int
    end_line: int
    kind: str  # "block" or "line"
    text: str


def _rel(path: Path, root: Path) -> str:
    return path.relative_to(root).as_posix()


def _line_at(source: str, offset: int) -> int:
    return source.count("\n", 0, offset) + 1


def _is_archived(rel_path: Path) -> bool:
    return "archive" in rel_path.parts


def _active_spec_files(root: Path) -> List[Tuple[Path, str]]:
    files: List[Tuple[Path, str]] = []
    for base, source in (
        (root / "openspec" / "specs", "spec"),
        (root / "openspec" / "changes", "change"),
    ):
        if not base.is_dir():
            continue
        for path in sorted(base.rglob("spec.md")):
            if _is_archived(path.relative_to(root)):
                continue
            files.append((path, source))
    return files


def _archived_codes(root: Path) -> Set[str]:
    base = root / "openspec"
    if not base.is_dir():
        return set()
    codes: Set[str] = set()
    for path in sorted(base.rglob("spec.md")):
        if not _is_archived(path.relative_to(root)):
            continue
        codes.update(ARCHIVED_SCENARIO_RE.findall(path.read_text(encoding="utf-8")))
    return codes


def _format_ranges(numbers: Sequence[int]) -> str:
    if not numbers:
        return ""
    ordered = sorted(set(numbers))
    ranges: List[str] = []
    start = prev = ordered[0]
    for number in ordered[1:]:
        if number == prev + 1:
            prev = number
            continue
        ranges.append(str(start) if start == prev else f"{start}-{prev}")
        start = prev = number
    ranges.append(str(start) if start == prev else f"{start}-{prev}")
    return ", ".join(ranges)


def _parse_spec_file(
    root: Path,
    path: Path,
    source: str,
    scenarios: Dict[str, Scenario],
    errors: List[Issue],
) -> Tuple[List[Scenario], List[Tuple[str, int, int]], List[Tuple[str, int]]]:
    """Parse one active spec file.

    Returns (file_scenarios, ordered_code_numbers, prose_refs) where
    ordered_code_numbers is [(short_code, number, line)] in file order and
    prose_refs is [(relative_path, line, token)] from non-header lines.
    """
    rel = _rel(path, root)
    domain = path.parent.name
    expected_short = DOMAIN_SHORT_CODES.get(domain)
    if expected_short is None:
        errors.append(
            Issue(
                f"unknown spec domain {domain!r} "
                "(register its short code in DOMAIN_SHORT_CODES)",
                rel,
                1,
            )
        )
    content = path.read_text(encoding="utf-8")
    lines = content.splitlines()

    file_scenarios: List[Scenario] = []
    ordered_numbers: List[Tuple[str, int, int]] = []
    prose_refs: List[Tuple[str, int]] = []
    seen_requirements: Dict[str, int] = {}

    current_requirement: Optional[Tuple[str, int, int]] = None
    delta_section: Optional[str] = None

    def finish_requirement() -> None:
        nonlocal current_requirement
        if current_requirement is not None:
            title, req_line, count = current_requirement
            if count == 0:
                errors.append(
                    Issue(
                        f"requirement {title!r} has no scenarios",
                        rel,
                        req_line,
                    )
                )
            current_requirement = None

    for line_number, line in enumerate(lines, 1):
        stripped = line.strip()

        if source == "change":
            section_match = re.match(
                r"^##\s+(ADDED|MODIFIED|REMOVED|RENAMED)\s+Requirements\s*$",
                stripped,
            )
            if section_match:
                delta_section = section_match.group(1)
                continue

        if stripped.startswith("### Requirement"):
            match = REQUIREMENT_HEADER_RE.match(stripped)
            finish_requirement()
            if not match:
                errors.append(
                    Issue(
                        "malformed requirement heading (expected '### Requirement: <title>')",
                        rel,
                        line_number,
                    )
                )
                continue
            title = match.group("title").strip()
            if not title:
                errors.append(Issue("requirement heading has an empty title", rel, line_number))
                continue
            if title in seen_requirements:
                errors.append(
                    Issue(
                        f"duplicate requirement title {title!r} "
                        f"(first at line {seen_requirements[title]})",
                        rel,
                        line_number,
                    )
                )
            else:
                seen_requirements[title] = line_number
            current_requirement = (title, line_number, 0)
            continue

        if re.match(r"^#{1,6}\s+Requirement\b", stripped):
            finish_requirement()
            errors.append(
                Issue(
                    "malformed requirement heading (expected '### Requirement: <title>')",
                    rel,
                    line_number,
                )
            )
            continue

        if re.match(r"^#{1,6}\s+Scenario\b", stripped):
            match = SCENARIO_HEADER_RE.match(line)
            if not match:
                errors.append(
                    Issue(
                        "malformed scenario header (expected "
                        "'#### Scenario RS.<3-4 uppercase>.<positive int>: <title>')",
                        rel,
                        line_number,
                    )
                )
                continue
            scenario_id = match.group(1)
            short_code = match.group("short")
            number = int(match.group("number"))
            title = match.group("title").strip()

            if current_requirement is None:
                errors.append(
                    Issue(
                        f"scenario {scenario_id} is not inside a requirement",
                        rel,
                        line_number,
                    )
                )
                requirement_title = ""
            else:
                requirement_title = current_requirement[0]
                current_requirement = (
                    requirement_title,
                    current_requirement[1],
                    current_requirement[2] + 1,
                )

            if expected_short is not None and short_code != expected_short:
                errors.append(
                    Issue(
                        f"scenario {scenario_id} short code {short_code} does not match "
                        f"domain {domain!r} (expected {expected_short})",
                        rel,
                        line_number,
                    )
                )

            if scenario_id in scenarios:
                previous = scenarios[scenario_id]
                if (
                    source == "change"
                    and delta_section == "MODIFIED"
                    and previous.source == "spec"
                ):
                    continue
                errors.append(
                    Issue(
                        f"duplicate scenario id {scenario_id} "
                        f"(first at {previous.path}:{previous.line})",
                        rel,
                        line_number,
                    )
                )
                continue

            scenario = Scenario(
                id=scenario_id,
                title=title,
                domain=domain,
                short_code=short_code,
                number=number,
                source=source,
                path=rel,
                line=line_number,
                requirement=requirement_title,
            )
            scenarios[scenario_id] = scenario
            file_scenarios.append(scenario)
            ordered_numbers.append((short_code, number, line_number))
            continue

        for match in PROSE_REF_RE.finditer(line):
            token = match.group(0).rstrip(".")
            prose_refs.append((rel, line_number, token))

    finish_requirement()
    return file_scenarios, ordered_numbers, prose_refs


def audit_specs(root: Path) -> SpecAudit:
    """Audit active specs and collect archived-only scenario ids."""
    root = Path(root).resolve()
    audit = SpecAudit(root=root)

    ordered_by_file: List[Tuple[str, List[Tuple[str, int, int]]]] = []
    all_prose_refs: List[Tuple[str, int, str]] = []

    for path, source in _active_spec_files(root):
        rel = _rel(path, root)
        audit.spec_files.append(rel)
        file_scenarios, ordered, prose_refs = _parse_spec_file(
            root, path, source, audit.scenarios, audit.errors
        )
        ordered_by_file.append((rel, ordered))
        all_prose_refs.extend(prose_refs)

    archived_codes = _archived_codes(root)
    audit.archived_only = archived_codes - set(audit.scenarios)

    for rel, line_number, token in all_prose_refs:
        if not SCENARIO_ID_RE.fullmatch(token):
            audit.errors.append(
                Issue(f"malformed scenario reference {token!r} in spec prose", rel, line_number)
            )
            continue
        if token in audit.scenarios:
            continue
        if token in audit.archived_only:
            audit.errors.append(
                Issue(
                    f"spec prose references archived-only scenario {token}",
                    rel,
                    line_number,
                )
            )
            continue
        audit.errors.append(
            Issue(
                f"dangling scenario reference {token} in spec prose "
                "(not found in active specs or active changes)",
                rel,
                line_number,
            )
        )

    # Informational advisories: numeric order and gaps never fail the audit.
    for rel, ordered in ordered_by_file:
        by_code: Dict[str, List[Tuple[int, int]]] = {}
        for short_code, number, line_number in ordered:
            by_code.setdefault(short_code, []).append((number, line_number))
        for short_code, entries in sorted(by_code.items()):
            numbers = [number for number, _ in entries]
            if numbers != sorted(numbers):
                audit.advisories.append(
                    Issue(
                        f"scenario numbering for RS.{short_code} is not in ascending "
                        "file order (informational)",
                        rel,
                        entries[0][1],
                    )
                )

    numbers_by_code: Dict[str, List[int]] = {}
    for scenario in audit.scenarios.values():
        numbers_by_code.setdefault(scenario.short_code, []).append(scenario.number)
    for short_code, numbers in sorted(numbers_by_code.items()):
        expected = set(range(min(numbers), max(numbers) + 1))
        missing = sorted(expected - set(numbers))
        if missing:
            audit.advisories.append(
                Issue(
                    f"numeric gaps in RS.{short_code} scenarios: "
                    f"{_format_ranges(missing)} (informational)"
                )
            )

    return audit


def lex_go_source(source: str) -> Tuple[str, List[GoComment]]:
    """Lex Go comments while respecting strings, raw strings and runes.

    Returns (masked_source, comments). ``masked_source`` has the same length
    and line layout as ``source`` with all comment and string/rune contents
    (including delimiters) replaced by spaces.
    """
    chars = list(source)
    comments: List[GoComment] = []
    length = len(source)

    def mask(start: int, end: int) -> None:
        for index in range(max(0, start), min(length, end)):
            if chars[index] not in "\r\n":
                chars[index] = " "

    index = 0
    while index < length:
        char = source[index]

        if char == "/" and index + 1 < length and source[index + 1] == "/":
            start = index
            index += 2
            while index < length and source[index] != "\n":
                index += 1
            comments.append(
                GoComment(
                    start=start,
                    end=index,
                    line=_line_at(source, start),
                    end_line=_line_at(source, max(start, index - 1)),
                    kind="line",
                    text=source[start:index],
                )
            )
            mask(start, index)
            continue

        if char == "/" and index + 1 < length and source[index + 1] == "*":
            start = index
            index += 2
            while index < length:
                if source[index] == "*" and index + 1 < length and source[index + 1] == "/":
                    index += 2
                    break
                index += 1
            comments.append(
                GoComment(
                    start=start,
                    end=index,
                    line=_line_at(source, start),
                    end_line=_line_at(source, max(start, index - 1)),
                    kind="block",
                    text=source[start:index],
                )
            )
            mask(start, index)
            continue

        if char == '"':
            start = index
            index += 1
            while index < length:
                if source[index] == "\\":
                    index += 2
                    continue
                if source[index] == '"':
                    index += 1
                    break
                index += 1
            mask(start, index)
            continue

        if char == "`":
            start = index
            index += 1
            while index < length:
                if source[index] == "`":
                    index += 1
                    break
                index += 1
            mask(start, index)
            continue

        if char == "'":
            start = index
            index += 1
            while index < length:
                if source[index] == "\\":
                    index += 2
                    continue
                if source[index] == "'":
                    index += 1
                    break
                index += 1
            mask(start, index)
            continue

        index += 1

    return "".join(chars), comments


def _header_body(comment: GoComment) -> str:
    body = comment.text
    if body.startswith("/*"):
        body = "  " + body[2:]
    if body.endswith("*/"):
        body = body[:-2] + "  "
    return body


def _strip_comment_decoration(line: str) -> str:
    stripped = line.lstrip()
    if stripped.startswith("*"):
        return stripped[1:]
    return line


def _parse_test_header(
    comment: GoComment,
    rel: str,
    func_name: str,
    specs: SpecAudit,
    errors: List[Issue],
) -> Tuple[str, ...]:
    body = _header_body(comment)
    lines = [_strip_comment_decoration(line) for line in body.splitlines()]

    def marker_line(index: int) -> int:
        return comment.line + index

    scenario_lines = [
        (index, line) for index, line in enumerate(lines) if SCENARIO_MARKER_RE.match(line)
    ]
    if not scenario_lines:
        errors.append(
            Issue(
                f"{func_name} lacks a Gherkin 'Scenario:' header marker",
                rel,
                comment.line,
            )
        )
    elif len(scenario_lines) > 1:
        errors.append(
            Issue(
                f"{func_name} header has {len(scenario_lines)} 'Scenario:' markers "
                "(expected exactly one)",
                rel,
                marker_line(scenario_lines[1][0]),
            )
        )

    if not any(WHEN_RE.match(line) for line in lines):
        errors.append(
            Issue(
                f"{func_name} Gherkin header is missing a 'When' step",
                rel,
                comment.line,
            )
        )
    if not any(THEN_RE.match(line) for line in lines):
        errors.append(
            Issue(
                f"{func_name} Gherkin header is missing a 'Then' step",
                rel,
                comment.line,
            )
        )

    related_lines = [
        (index, line) for index, line in enumerate(lines) if RELATED_MARKER_RE.match(line)
    ]
    if not related_lines:
        errors.append(
            Issue(
                f"{func_name} header is missing a 'Related spec scenarios:' line",
                rel,
                comment.line,
            )
        )
        return ()
    if len(related_lines) > 1:
        errors.append(
            Issue(
                f"{func_name} header has {len(related_lines)} "
                "'Related spec scenarios:' lines (expected exactly one)",
                rel,
                marker_line(related_lines[1][0]),
            )
        )

    related_index, related_line = related_lines[0]
    raw_refs = related_line.split(":", 1)[1].strip()
    if not raw_refs:
        errors.append(
            Issue(
                f"{func_name} 'Related spec scenarios:' line has no scenario codes",
                rel,
                marker_line(related_index),
            )
        )
        return ()

    valid: List[str] = []
    for raw_token in raw_refs.split(","):
        token = raw_token.strip()
        if not SCENARIO_ID_RE.fullmatch(token):
            errors.append(
                Issue(
                    f"{func_name} has malformed Related spec scenario token {token!r}",
                    rel,
                    marker_line(related_index),
                )
            )
            continue
        if token in specs.archived_only:
            errors.append(
                Issue(
                    f"{func_name} references archived-only scenario {token}",
                    rel,
                    marker_line(related_index),
                )
            )
            continue
        if token not in specs.scenarios:
            errors.append(
                Issue(
                    f"{func_name} references unknown scenario {token}",
                    rel,
                    marker_line(related_index),
                )
            )
            continue
        if token not in valid:
            valid.append(token)

    return tuple(valid)


def test_files(root: Path) -> List[Tuple[Path, str]]:
    """Return (path, test_type) for Go test files in internal/, cmd/, test/."""
    root = Path(root).resolve()
    files: List[Tuple[Path, str]] = []
    for top in ("internal", "cmd", "test"):
        base = root / top
        if not base.is_dir():
            continue
        for path in sorted(base.rglob("*_test.go")):
            rel = path.relative_to(root)
            if any(part in ("mock", "third_party") for part in rel.parts):
                continue
            test_type = "integration" if top == "test" else "unit"
            files.append((path, test_type))
    return files


def _audit_test_file(
    root: Path,
    path: Path,
    test_type: str,
    specs: SpecAudit,
    functions: List[TestFunction],
    errors: List[Issue],
) -> None:
    rel = _rel(path, root)
    source = path.read_text(encoding="utf-8")
    masked, comments = lex_go_source(source)
    block_comments = sorted(
        (comment for comment in comments if comment.kind == "block"),
        key=lambda comment: comment.start,
    )

    associated_starts: Set[int] = set()

    for match in TEST_FUNC_RE.finditer(masked):
        name = match.group("name")
        function_line = _line_at(source, match.start())
        kind = "benchmark" if name.startswith("Benchmark") else "test"

        prior_blocks = [
            comment for comment in block_comments if comment.end <= match.start()
        ]
        associated = prior_blocks[-1] if prior_blocks else None
        if associated is not None and masked[associated.end : match.start()].strip() != "":
            associated = None

        if associated is None:
            errors.append(
                Issue(
                    f"{name} lacks an adjacent block-comment Gherkin Scenario: header "
                    "(docs/project.md testing standards)",
                    rel,
                    function_line,
                )
            )
            scenarios: Tuple[str, ...] = ()
        else:
            associated_starts.add(associated.start)
            scenarios = _parse_test_header(associated, rel, name, specs, errors)

        functions.append(
            TestFunction(
                path=rel,
                line=function_line,
                name=name,
                kind=kind,
                test_type=test_type,
                scenarios=scenarios,
            )
        )

    for comment in comments:
        if "Related spec scenarios:" not in comment.text:
            continue
        if comment.kind == "block" and comment.start in associated_starts:
            continue
        offset = comment.text.index("Related spec scenarios:")
        line_number = comment.line + comment.text[:offset].count("\n")
        errors.append(
            Issue(
                "orphan 'Related spec scenarios:' line is not in a block-comment "
                "header attached to a test/benchmark function",
                rel,
                line_number,
            )
        )


def audit_tests(root: Path, specs: SpecAudit) -> TestAudit:
    """Audit all Go test files and validate their scenario references."""
    root = Path(root).resolve()
    audit = TestAudit(root=root)
    for path, test_type in test_files(root):
        audit.test_files.append(_rel(path, root))
        _audit_test_file(
            root, path, test_type, specs, audit.functions, audit.errors
        )
    return audit


def audit_repository(root: Path) -> RepositoryAudit:
    """Run both spec and test audits for a repository root."""
    root = Path(root).resolve()
    specs = audit_specs(root)
    tests = audit_tests(root, specs)
    return RepositoryAudit(root=root, specs=specs, tests=tests)


def validate_root(root: Path) -> Optional[Issue]:
    """Return an error issue when a project root directory does not exist."""
    if root.is_dir():
        return None
    return Issue(f"project root does not exist or is not a directory: {root}")


def main() -> int:
    parser = argparse.ArgumentParser(
        description="Audit OpenSpec specs, Go test headers and related metadata"
    )
    parser.add_argument(
        "--root",
        type=str,
        default=str(Path(__file__).resolve().parent.parent),
        help="Project root directory (default: repository root)",
    )
    args = parser.parse_args()

    root = Path(args.root).resolve()
    root_issue = validate_root(root)
    if root_issue is not None:
        print(root_issue.format(), file=sys.stderr)
        return 1

    audit = audit_repository(root)
    for issue in audit.errors:
        print(issue.format(), file=sys.stderr)
    if audit.errors:
        print(
            f"\n{len(audit.errors)} spec/header/related metadata error(s) found.",
            file=sys.stderr,
        )
        return 1

    print(
        f"Audited {len(audit.specs.spec_files)} spec file(s) and "
        f"{len(audit.tests.functions)} test/benchmark function(s): no errors.",
        file=sys.stderr,
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
