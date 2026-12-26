"""Two-phase PR cross-reference extraction shared by fetch and the sequencer."""
import pathlib
import subprocess
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).parent))
from _load import ROOT, engine

engine()
from repo_engine.cross_ref import extract_cross_references  # noqa: E402
from repo_engine import fetch, sequencer  # noqa: E402

REPO = "kyverno/kyverno"


def refs(text, repo=REPO):
    return extract_cross_references(text, repo)


class IssueGaps(unittest.TestCase):
    def test_full_github_pull_url_is_extracted(self):
        self.assertEqual(refs("Depends on https://github.com/kyverno/kyverno/pull/72"), {72})

    def test_full_github_issue_url_is_extracted(self):
        self.assertEqual(refs("Blocked by https://github.com/kyverno/kyverno/issues/88"), {88})

    def test_multiple_references_on_one_line_are_all_kept(self):
        self.assertEqual(refs("Depends on #72 and #73"), {72, 73})

    def test_negated_depends_on_is_ignored(self):
        self.assertEqual(refs("no longer depends on #72"), set())

    def test_negated_blocked_by_is_ignored(self):
        self.assertEqual(refs("not blocked by #72 anymore"), set())

    def test_parent_prose_is_not_a_dependency(self):
        self.assertEqual(refs("Fixes the parent #72 selector bug"), set())
        self.assertEqual(refs("Fixes the parent PR #72 selector bug"), set())
        self.assertEqual(refs("Updates the parent issue #72 handler"), set())
        self.assertEqual(refs("the parent issue #72"), set())

    def test_fetch_and_sequencer_share_one_extractor(self):
        self.assertIs(fetch.extract_cross_references, extract_cross_references)
        self.assertIs(sequencer.extract_cross_references, extract_cross_references)
        self.assertFalse(hasattr(sequencer, "CROSS_REF_PATTERN"))


class RealWorldKyvernoPatterns(unittest.TestCase):
    def test_mid_sentence_depends_on_after_semicolon(self):
        self.assertEqual(refs("Finish the CEL work; depends on #17708"), {17708})

    def test_supersedes_after_a_refs_sentence(self):
        self.assertEqual(refs("Refs #13751. This supersedes #13913"), {13913})

    def test_and_separated_references(self):
        self.assertEqual(refs("Depends on #10 and #11"), {10, 11})

    def test_comma_separated_references(self):
        self.assertEqual(refs("Depends on #10, #11"), {10, 11})

    def test_slash_separated_references(self):
        self.assertEqual(refs("Depends on #10 / #11"), {10, 11})

    def test_oxford_comma_list(self):
        self.assertEqual(refs("Blocked by #72, #73, and #74"), {72, 73, 74})

    def test_parent_colon_syntax(self):
        self.assertEqual(refs("Parent: #17701"), {17701})

    def test_stacks_on_top_of(self):
        self.assertEqual(refs("Stacks on top of #17695"), {17695})

    def test_repo_qualified_same_repo(self):
        self.assertEqual(refs("depends on kyverno/kyverno#17720"), {17720})


class NoiseAndMarkdown(unittest.TestCase):
    def test_fenced_code_block_is_ignored(self):
        body = "Depends on #10\n```\nDepends on #99\n```\n"
        self.assertEqual(refs(body), {10})

    def test_tilde_fenced_code_block_is_ignored(self):
        body = "Blocked by #10\n~~~\nBlocked by #99\n~~~\n"
        self.assertEqual(refs(body), {10})

    def test_inline_code_is_ignored(self):
        self.assertEqual(refs("Use `Depends on #99` in the template. Depends on #10"), {10})

    def test_multi_backtick_inline_code_is_ignored(self):
        self.assertEqual(refs("``Depends on #99``"), set())
        self.assertEqual(refs("Depends on #10 and ``Depends on #99``"), {10})
        self.assertEqual(refs("```Depends on #99```"), set())
        self.assertEqual(refs("See ``Depends on #99`` then Depends on #10"), {10})

    def test_html_comment_pr_template_is_ignored(self):
        body = "<!-- Depends on #99 -->\nDepends on #10\n"
        self.assertEqual(refs(body), {10})

    def test_url_fragment_is_not_a_bare_reference(self):
        body = "Depends on #10\nSee https://github.com/kyverno/kyverno/pull/10#issuecomment-999\n"
        self.assertEqual(refs(body), {10})

    def test_discussion_and_line_fragments_are_not_bare_references(self):
        self.assertEqual(refs("Depends on #10 and see #discussion_r123 and #L45"), {10})


class RepoFiltering(unittest.TestCase):
    def test_external_repo_qualified_reference_is_ignored(self):
        self.assertEqual(refs("Depends on kyverno/api#42"), set())

    def test_external_github_url_is_ignored(self):
        self.assertEqual(refs("Depends on https://github.com/other/repo/pull/99"), set())

    def test_repo_comparison_is_case_insensitive(self):
        self.assertEqual(refs("Depends on Kyverno/Kyverno#72"), {72})

    def test_url_owner_repo_comparison_is_case_insensitive(self):
        self.assertEqual(refs("Depends on https://github.com/Kyverno/Kyverno/pull/72"), {72})

    def test_url_with_files_suffix_query_and_fragment(self):
        url = "https://github.com/kyverno/kyverno/pull/72/files?diff=split#discussion_r1"
        self.assertEqual(refs(f"Depends on {url}"), {72})

    def test_wrapped_and_markdown_urls(self):
        self.assertEqual(refs("Depends on <https://github.com/kyverno/kyverno/pull/72>"), {72})
        self.assertEqual(refs("Depends on [#72](https://github.com/kyverno/kyverno/pull/72)"), {72})
        self.assertEqual(refs("(Depends on https://github.com/kyverno/kyverno/pull/72)"), {72})

    def test_descriptive_markdown_link_labels_extract_the_target_url(self):
        self.assertEqual(
            refs("Depends on [the prerequisite](https://github.com/kyverno/kyverno/pull/72)"),
            {72},
        )

    def test_multiple_descriptive_markdown_links_are_all_kept(self):
        self.assertEqual(
            refs(
                "Depends on [the prerequisite](https://github.com/kyverno/kyverno/pull/72) "
                "and [the follow-up](https://github.com/kyverno/kyverno/pull/73)"
            ),
            {72, 73},
        )

    def test_qualified_reference_from_another_repo_is_not_treated_as_bare(self):
        self.assertEqual(refs("Depends on other/repo#72"), set())


class ClausesAndNegation(unittest.TestCase):
    def test_mixed_negated_and_positive_clauses(self):
        self.assertEqual(refs("No longer depends on #10; now blocked by #20 and #30"), {20, 30})

    def test_fixes_before_depends_on_does_not_steal_the_closing_ref(self):
        self.assertEqual(refs("Fixes #10, depends on #20 and #30"), {20, 30})

    def test_depending_on_keyword(self):
        self.assertEqual(refs("This change is depending on #55"), {55})

    def test_part_of_keyword(self):
        self.assertEqual(refs("Part of #12"), {12})

    def test_follow_up_variants(self):
        self.assertEqual(refs("Follow-up to #8"), {8})
        self.assertEqual(refs("Follow up to #8"), {8})
        self.assertEqual(refs("Followup to #8"), {8})

    def test_stacked_on_keyword(self):
        self.assertEqual(refs("Stacked on #4"), {4})

    def test_parent_pr_and_parent_is_syntax(self):
        self.assertEqual(refs("Parent: #72"), {72})
        self.assertEqual(refs("Parent PR: #72"), {72})
        self.assertEqual(refs("Parent PR #72"), {72})
        self.assertEqual(refs("Parent issue #72"), {72})
        self.assertEqual(refs("Parent is #72"), {72})
        self.assertEqual(refs("Parent #72"), {72})
        self.assertEqual(refs("Parent kyverno/kyverno#72"), {72})
        self.assertEqual(refs("Parent https://github.com/kyverno/kyverno/pull/72"), {72})

    def test_does_not_depend_on(self):
        self.assertEqual(refs("This does not depend on #72"), set())

    def test_unrelated_to_is_negation(self):
        self.assertEqual(refs("Unrelated to depends on #72"), set())

    def test_without_negation(self):
        self.assertEqual(refs("Landed without depending on #72"), set())

    def test_distant_not_does_not_negate_a_later_dependency(self):
        self.assertEqual(refs("Do not merge until this depends on #20"), {20})
        self.assertEqual(refs("I am not sure, depends on #20"), {20})

    def test_unclosed_html_comment_is_ignored(self):
        self.assertEqual(refs("Depends on #10\n<!-- Depends on #99"), {10})

    def test_bullet_list_clauses(self):
        body = "- Depends on #10\n- Blocked by #11\n"
        self.assertEqual(refs(body), {10, 11})

    def test_url_is_not_split_on_dots_or_slashes(self):
        self.assertEqual(
            refs("Depends on https://github.com/kyverno/kyverno/pull/72 and #73"),
            {72, 73},
        )

    def test_reference_after_dependency_list_with_fixes_is_not_included(self):
        self.assertEqual(refs("Depends on #20, fixes #10"), {20})


class EmptyInput(unittest.TestCase):
    def test_none_empty_and_whitespace(self):
        self.assertEqual(extract_cross_references(None), set())
        self.assertEqual(extract_cross_references(""), set())
        self.assertEqual(extract_cross_references("   \n\t"), set())

    def test_default_target_repo_is_kyverno(self):
        self.assertEqual(extract_cross_references("Depends on kyverno/kyverno#5"), {5})
        self.assertEqual(extract_cross_references("Depends on other/repo#5"), set())


class Callers(unittest.TestCase):
    def test_sequencer_orders_multi_ref_and_url_bodies(self):
        result = sequencer.sequence(
            [
                {"number": 5, "body": "Depends on #6 and #7"},
                {"number": 6},
                {"number": 7, "body": "Depends on https://github.com/example-org/x/pull/6"},
            ],
            "main",
            repo="example-org/x",
        )
        tiers = {p["pr"]: t["tier"] for t in result["tiers"] for p in t["prs"]}
        self.assertLess(tiers[6], tiers[5])
        self.assertLess(tiers[7], tiers[5])
        self.assertLess(tiers[6], tiers[7])

    def test_sequencer_ignores_negated_and_parent_prose(self):
        result = sequencer.sequence(
            [
                {"number": 5, "body": "no longer depends on #6. Fixes the parent #6 selector bug"},
                {"number": 6},
            ],
            "main",
            repo="example-org/x",
        )
        self.assertEqual(len(result["tiers"]), 1)

    def test_engine_modules_import_from_another_working_directory(self):
        script = (
            "import sys; sys.path.insert(0, %r); "
            "from repo_engine.cross_ref import extract_cross_references; "
            "from repo_engine import fetch, sequencer; "
            "assert extract_cross_references('Depends on #9') == {9}; "
            "assert fetch.extract_cross_references is extract_cross_references; "
            "assert sequencer.extract_cross_references is extract_cross_references"
        ) % str(ROOT / "engine")
        completed = subprocess.run(
            [sys.executable, "-c", script],
            cwd="/tmp",
            check=False,
            capture_output=True,
            text=True,
        )
        self.assertEqual(completed.returncode, 0, completed.stderr)


if __name__ == "__main__":
    unittest.main()
