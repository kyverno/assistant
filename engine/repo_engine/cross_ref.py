"""Extract PR/issue numbers a body declares as dependencies.

Shared by fetch (to resolve references outside the current candidate set) and the sequencer
(to add hard "explicit reference" edges). Stdlib only.
"""

from __future__ import annotations

import re
from typing import Optional

_HTML_COMMENT = re.compile(r"<!--.*?(?:-->|$)", re.DOTALL)
_FENCED_BLOCK = re.compile(r"(```|~~~)[^\n]*\n.*?(?:\1|$)", re.DOTALL)
# CommonMark inline code: a run of N backticks opens a span that closes on the next
# run of exactly N backticks, so ``Depends on #99`` is stripped as one span.
_INLINE_CODE = re.compile(r"(?<!`)(`+)(?!`)([\s\S]*?)(?<!`)\1(?!`)")
_URL = re.compile(r"https?://[^\s<>]+", re.IGNORECASE)
_PLACEHOLDER = re.compile(r"@@URL(\d+)@@")

# Longer phrases first so "depending on" is not consumed as a shorter neighbour, and so
# "stacks on top of" wins over "stacks on".
_KEYWORD = re.compile(
    r"(?:"
    r"\b(?:depending on|depends on|depend on)\b|"
    r"\bblocked by\b|"
    r"\b(?:follow-up to|follow up to|followup to)\b|"
    r"\b(?:stacks on top of|stacked on top of|stack on top of)\b|"
    r"\b(?:stacks on|stacked on|stack on)\b|"
    r"\bsupersedes\b|"
    r"\brequires\b|"
    r"\bpart of\b"
    r")",
    re.IGNORECASE,
)

# Parent declarations are only dependencies when they open the clause. Mid-sentence
# prose such as "Fixes the parent PR #72 selector bug" is not a dependency.
_PARENT_KEYWORD = re.compile(
    r"^parent(?:"
    r"(?:\s+(?:pr|issue|pull request))?\s*:|"
    r"\s+(?:pr|issue|pull request)\b|"
    r"\s+is\b|"
    r"(?=\s+(?:#|https?://|[\w.-]+/[\w.-]+#))"
    r")",
    re.IGNORECASE,
)

_NEGATION = re.compile(
    r"(?:"
    r"\bno longer\b|"
    r"\bunrelated to\b|"
    r"\bdoes not\b|\bdoesn't\b|"
    r"\bis not\b|\bisn't\b|"
    r"\bwill not\b|\bwon't\b|"
    r"\bcannot\b|\bcan't\b|"
    r"\bnever\b|\bwithout\b|\bnot\b"
    r")(?:\s+(?:really|actually|currently|yet|still|longer))?\s*$",
    re.IGNORECASE,
)

_GITHUB_URL = re.compile(
    r"https?://github\.com/(?P<owner>[\w.-]+)/(?P<repo>[\w.-]+)/(?:pull|issues)/(?P<num>\d+)"
    r"(?:/(?:files|commits|checks))?"
    r"(?:\?[^\s#]*)?"
    r"(?:#[^\s]*)?",
    re.IGNORECASE,
)
_QUALIFIED = re.compile(
    r"(?P<owner>[\w.-]+)/(?P<repo>[\w.-]+)#(?P<num>\d+)\b",
    re.IGNORECASE,
)
_BARE = re.compile(r"#(?P<num>\d+)\b")
_REF_PREFIX = re.compile(r"(?:(?:pull\s+request|pr|issue)\s+)", re.IGNORECASE)
_LIST_SEP = re.compile(r"\s*(?:,|/|&|\band\b|\bor\b)\s*", re.IGNORECASE)
_MD_LINK = re.compile(r"\[([^\]]+)\]\((https?://[^)\s]+)\)")
_OPEN_WRAP = "<("
_CLOSE_WRAP = ">])."
_SENTENCE_SPLIT = re.compile(r"(?<=[.!?])\s+")
_BULLET = re.compile(r"^\s*(?:[-*+]|\d+[.)])\s+")


def extract_cross_references(text: Optional[str], target_repo: str = "kyverno/kyverno") -> set[int]:
    """Return PR/issue numbers this text declares as dependencies of `target_repo`."""
    if text is None:
        return set()
    cleaned = _normalize(str(text))
    if not cleaned.strip():
        return set()
    wanted = (target_repo or "").strip().lower()
    found: set[int] = set()
    for clause in _clauses(cleaned):
        found.update(_refs_in_clause(clause, wanted))
    return found


def _normalize(text: str) -> str:
    text = _HTML_COMMENT.sub(" ", text)
    text = _FENCED_BLOCK.sub(" ", text)
    text = _INLINE_CODE.sub(" ", text)
    return text


def _clauses(text: str) -> list[str]:
    urls: list[str] = []

    def stash(match: re.Match[str]) -> str:
        urls.append(match.group(0))
        return f"@@URL{len(urls) - 1}@@"

    protected = _URL.sub(stash, text)
    clauses: list[str] = []
    for raw_line in protected.splitlines() or [protected]:
        line = _BULLET.sub("", raw_line).strip()
        if not line:
            continue
        for semi in line.split(";"):
            piece = semi.strip()
            if not piece:
                continue
            for sentence in _SENTENCE_SPLIT.split(piece):
                sentence = sentence.strip()
                if sentence:
                    clauses.append(_restore(sentence, urls))
    return clauses


def _restore(text: str, urls: list[str]) -> str:
    def put_back(match: re.Match[str]) -> str:
        index = int(match.group(1))
        return urls[index] if 0 <= index < len(urls) else match.group(0)

    return _PLACEHOLDER.sub(put_back, text)


def _refs_in_clause(clause: str, target_repo: str) -> set[int]:
    found: set[int] = set()
    parent = _PARENT_KEYWORD.match(clause)
    if parent:
        found.update(_refs_after(clause[parent.end() :], target_repo))
    for match in _KEYWORD.finditer(clause):
        prefix = clause[: match.start()]
        if _NEGATION.search(prefix):
            continue
        found.update(_refs_after(clause[match.end() :], target_repo))
    return found


def _refs_after(text: str, target_repo: str) -> set[int]:
    found: set[int] = set()
    pos = 0
    length = len(text)
    while pos < length and text[pos] in " \t:":
        pos += 1
    saw_ref = False
    while pos < length:
        prefix = _REF_PREFIX.match(text, pos)
        if prefix:
            pos = prefix.end()
        while pos < length and text[pos] in _OPEN_WRAP:
            pos += 1
        parsed = _parse_ref(text, pos, target_repo)
        if parsed is None:
            break
        number, end = parsed
        if number is not None:
            found.add(number)
        saw_ref = True
        pos = end
        while pos < length and text[pos] in _CLOSE_WRAP:
            pos += 1
        saw_sep = False
        while True:
            sep = _LIST_SEP.match(text, pos)
            if not sep:
                break
            saw_sep = True
            pos = sep.end()
        if saw_sep:
            continue
        if pos < length and text[pos] in " \t":
            nxt = pos
            while nxt < length and text[nxt] in " \t":
                nxt += 1
            if _parse_ref(text, nxt, target_repo) is not None or _REF_PREFIX.match(text, nxt):
                pos = nxt
                continue
        break
    if not saw_ref:
        return set()
    return found


def _parse_ref(text: str, pos: int, target_repo: str) -> Optional[tuple[Optional[int], int]]:
    md = _MD_LINK.match(text, pos)
    if md:
        inner = _parse_ref(md.group(1).strip(), 0, target_repo)
        if inner is not None and inner[1] == len(md.group(1).strip()):
            return inner[0], md.end()
        linked = _parse_ref(md.group(2), 0, target_repo)
        if linked is not None:
            return linked[0], md.end()
        return None
    url = _GITHUB_URL.match(text, pos)
    if url:
        repo = f"{url.group('owner')}/{url.group('repo')}".lower()
        number = int(url.group("num")) if target_repo and repo == target_repo else None
        return number, url.end()
    qualified = _QUALIFIED.match(text, pos)
    if qualified:
        repo = f"{qualified.group('owner')}/{qualified.group('repo')}".lower()
        number = int(qualified.group("num")) if target_repo and repo == target_repo else None
        return number, qualified.end()
    bare = _BARE.match(text, pos)
    if bare:
        return int(bare.group("num")), bare.end()
    return None
