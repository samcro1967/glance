"""Interpret CodeQL 2.1.0 SARIF for the local pre-PR security gate."""

from collections import Counter
from dataclasses import dataclass
from decimal import Decimal
import hashlib
import json
from re import fullmatch
from pathlib import PurePosixPath
from urllib.parse import unquote

from pr_security import LANGUAGES


@dataclass(frozen=True)
class Finding:
    language: str
    rule: str
    severity: str
    path: str
    line: int
    message: str
    fingerprint: str
    blocking: bool
    flow: str = ""


def require(condition, message):
    if not condition:
        raise ValueError(message)


def severity(rule, result):
    properties = rule.get("properties", {})
    tags = properties.get("tags", [])
    require(isinstance(tags, list) and all(isinstance(tag, str) for tag in tags),
            "Invalid CodeQL rule tags")
    if "security-severity" in properties or "security" in tags:
        score = Decimal(str(properties["security-severity"]))
        require(score.is_finite() and 0 < score <= 10, "Invalid CodeQL security severity")
        for threshold, name in ((9, "critical"), (7, "high"), (4, "medium"), (0, "low")):
            if score >= threshold:
                return name, name != "low"

    level = result.get("level", rule.get("defaultConfiguration", {}).get("level"))
    require(level in {"error", "warning", "note", "none"}, "Unknown CodeQL result level")
    problem = properties.get("problem.severity")
    require(problem in {None, "error", "warning", "recommendation"},
            "Unknown CodeQL problem severity")
    if level == "error" or problem == "error":
        return "error", True
    return level, False


def source_path(location):
    artifact = location["artifactLocation"]
    path = unquote(artifact["uri"], errors="strict")
    parts = PurePosixPath(path).parts
    require(artifact.get("uriBaseId") == "%SRCROOT%" and parts and
            parts[0] != "/" and ".." not in parts and not any(ord(c) < 32 for c in path),
            f"Invalid CodeQL source location {path!r}")
    return path


def flow_digest(result):
    def position(item):
        physical = item["location"]["physicalLocation"]
        region = physical.get("region", {})
        return [source_path(physical), *[region.get(field, 0)
                                       for field in ("startLine", "startColumn", "endLine", "endColumn")]]

    flows = sorted([position(item) for item in thread["locations"]]
                   for flow in result.get("codeFlows", []) for thread in flow["threadFlows"])
    return hashlib.sha256(json.dumps(flows).encode()).hexdigest() if flows else ""


def read_sarif(data, language, version, expected_files, pack):
    require(language in LANGUAGES, f"Unsupported CodeQL language {language}")
    require(data["version"] == "2.1.0" and len(data["runs"]) == 1,
            "Unexpected CodeQL SARIF format or run count")
    run, = data["runs"]
    driver = run["tool"]["driver"]
    require(driver["name"] == "CodeQL" and driver["semanticVersion"] == version
            and run["automationDetails"]["id"] == f"/language:{language}/",
            "Unexpected CodeQL version, tool or analysis category")
    extensions = run["tool"]["extensions"]
    require(any(extension.get("name") == pack for extension in extensions),
            f"Missing CodeQL query pack {pack}")
    rules = driver["rules"]
    require(isinstance(rules, list) and rules, "Missing CodeQL rule inventory")
    identifiers = [rule["id"] for rule in rules]
    require(all(isinstance(rule, str) and rule for rule in identifiers)
            and len(set(identifiers)) == len(rules), "Invalid CodeQL rule inventory")

    invocation, = run["invocations"]
    require(invocation["executionSuccessful"] is True, "Unsuccessful CodeQL invocation")
    prefix = {"javascript-typescript": "js", "python": "py"}.get(language, language)
    covered = set()
    baseline = set()
    modes = []
    for notification in invocation["toolExecutionNotifications"]:
        if notification["level"] == "error":
            raise ValueError(f"CodeQL diagnostic error: {notification['message']['text']}")
        rule_id = notification["descriptor"]["id"]
        if rule_id == "cli/build-mode":
            modes.append(notification["properties"]["attributes"]["buildMode"])
        sets = {f"{prefix}/diagnostics/successfully-extracted-files": covered,
                f"{prefix}/baseline/expected-extracted-files": baseline}
        if rule_id in sets:
            for entry in notification["locations"]:
                location = entry["physicalLocation"]
                if location["artifactLocation"].get("uriBaseId") == "%SRCROOT%":
                    sets[rule_id].add(source_path(location))
    require(modes == (["autobuild"] if language == "go" else ["none"]),
            "Unexpected or missing CodeQL build mode")
    if language == "javascript-typescript":
        require(baseline, "Missing JavaScript/TypeScript coverage baseline")
        expected_files = expected_files | baseline
    missing = expected_files - covered
    require(expected_files and not missing, f"Incomplete {language} extraction: {sorted(missing)}")

    findings = []
    require(isinstance(run["results"], list), "Missing CodeQL results array")
    for result in run["results"]:
        index = result["ruleIndex"]
        require(type(index) is int and 0 <= index < len(rules), "Invalid SARIF rule index")
        rule = rules[index]
        require(rule["id"] == result["ruleId"], "Mismatched SARIF rule identity")
        name, blocking = severity(rule, result)
        location = result["locations"][0]["physicalLocation"]
        path = source_path(location)
        line = location["region"]["startLine"]
        require(type(line) is int and line > 0, "Invalid SARIF finding line")
        message = result["message"]["text"]
        fingerprint = result.get("partialFingerprints", {}).get("primaryLocationLineHash", "")
        require(isinstance(message, str) and isinstance(fingerprint, str), "Invalid SARIF finding")
        findings.append(Finding(language, rule["id"], name, path, line, message, fingerprint, blocking,
                                flow_digest(result)))
    return findings, {"rules": len(rules), "covered": len(covered)}


def source_digest(snapshot, paths):
    return {path: hashlib.sha256((snapshot / path).read_bytes()).hexdigest() for path in paths}


def classify(findings, exceptions, snapshot):
    """Match only one finding per reviewed identity and source dependency set."""
    identities = Counter((item.language, item.rule, item.path, item.fingerprint) for item in findings)
    approved = {}
    alerts = set()
    for entry in exceptions:
        key = tuple(entry[field] for field in ("language", "rule", "path", "fingerprint"))
        require(key not in approved and entry["alert"] not in alerts and entry["rationale"]
                and key[0] in LANGUAGES and key[3] and key[2] in entry["sources"]
                and (entry["flow"] == "" or fullmatch(r"[0-9a-f]{64}", entry["flow"])),
                "Invalid or duplicate CodeQL exception")
        for path, digest in entry["sources"].items():
            require(not PurePosixPath(path).is_absolute() and ".." not in PurePosixPath(path).parts
                    and fullmatch(r"[0-9a-f]{64}", digest), "Invalid CodeQL exception source digest")
        approved[key] = entry
        alerts.add(entry["alert"])

    classified = []
    matched = set()
    for item in findings:
        key = item.language, item.rule, item.path, item.fingerprint
        entry = approved.get(key)
        if entry and identities[key] == 1 and item.flow == entry["flow"]:
            try:
                current = source_digest(snapshot, entry["sources"])
            except FileNotFoundError:
                current = {}
            if current == entry["sources"]:
                matched.add(entry["alert"])
                classified.append((item, entry["alert"]))
                continue
        classified.append((item, None))
    return classified, sorted(alerts - matched)
