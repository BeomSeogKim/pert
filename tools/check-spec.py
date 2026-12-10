#!/usr/bin/env python3
"""Mechanical check of spec/: identifiers, references, links and hygiene.

1. Every rule identifier is defined once.
2. Every rule identifier mentioned in spec/ is defined.
3. Every diagnostic code has one registry row, and every code mentioned in
   spec/ has a row.
4. Every link to a chapter file names a file that exists, and every chapter
   is listed in spec/README.md.
5. No drafting mark, session name or local path is present.

Exit status 0 when all hold, 1 otherwise. Usage: tools/check-spec.py
"""
import pathlib
import re
import sys

SPEC = pathlib.Path(__file__).resolve().parent.parent / "spec"
PREFIXES = "STOEAXPCGDHIBFYKJVQM"
RULE = re.compile(r"^- \*\*([%s]\d+)\.\*\* " % PREFIXES)
REF = re.compile(r"\b([%s]\d+)\b" % PREFIXES)
CODE_ROW = re.compile(r"^\| ([A-Z]+\.\d{4}) \|")
CODE_REF = re.compile(r"\b([A-Z]+\.\d{4})\b")
LINK = re.compile(r"\]\(([^)#]+\.md)(?:#[^)]*)?\)")
CHAPTER = re.compile(r"^\d\d-[a-z0-9-]+\.md$")
UNWANTED = re.compile(
    r"\*\((?:Document|Amended by|Extended by|Adds to|Amends)\b"
    r"|@[a-z]+\d\b|\b[Dd]ocuments? \d|/Users/|/home/")


def main():
    errors = []
    files = sorted(SPEC.glob("*.md"))
    chapters = [p for p in files if CHAPTER.match(p.name)]
    text = {p: p.read_text().split("\n") for p in files}

    rules = set()
    for path in chapters:
        for line in text[path]:
            m = RULE.match(line)
            if m and m.group(1) in rules:
                errors.append("%s: rule %s is defined twice" % (path.name, m.group(1)))
            elif m:
                rules.add(m.group(1))

    codes = set()
    for path in chapters:
        for line in text[path]:
            m = CODE_ROW.match(line)
            if m and m.group(1) in codes:
                errors.append("%s: code %s has two rows" % (path.name, m.group(1)))
            elif m:
                codes.add(m.group(1))

    for path in files:
        for n, line in enumerate(text[path], 1):
            at = "%s:%d" % (path.name, n)
            for ref in REF.findall(line):
                if ref not in rules:
                    errors.append("%s: rule %s is not defined" % (at, ref))
            for ref in CODE_REF.findall(line):
                if ref not in codes:
                    errors.append("%s: code %s has no row" % (at, ref))
            for target in LINK.findall(line):
                if "://" not in target and not (path.parent / target).exists():
                    errors.append("%s: link to %s, which does not exist" % (at, target))
            m = UNWANTED.search(line)
            if m:
                errors.append("%s: %r does not belong in a public file" % (at, m.group(0)))

    readme = SPEC / "README.md"
    listed = "\n".join(text.get(readme, []))
    for path in chapters:
        if path.name not in listed:
            errors.append("README.md does not list %s" % path.name)

    print("%d chapters, %d rules, %d diagnostic codes" % (len(chapters), len(rules), len(codes)))
    for e in errors:
        print("error: " + e)
    return 1 if errors else 0


if __name__ == "__main__":
    sys.exit(main())
