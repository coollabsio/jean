package gitlab

import (
	"encoding/json"
	"strings"
	"testing"
)

// Ports of the #[cfg(test)] module in gitlab_issues.rs and the
// extract_host / extract_repo_path tests in provider.rs.

func TestMapStateToUppercase(t *testing.T) {
	for in, want := range map[string]string{"opened": "OPEN", "closed": "CLOSED", "merged": "MERGED", "locked": "LOCKED", "other": "other"} {
		assertEqual(t, mapState(in), want)
	}
}

func TestStateParams(t *testing.T) {
	assertEqual(t, issueStateParam("open"), "opened")
	assertEqual(t, issueStateParam("closed"), "closed")
	assertEqual(t, issueStateParam("all"), "")
	assertEqual(t, mrStateParam("merged"), "merged")
	assertEqual(t, mrStateParam("closed"), "closed")
	assertEqual(t, mrStateParam("open"), "opened")
	assertEqual(t, mrStateParam("all"), "")
}

func derefOr(s *string, none string) string {
	if s == nil {
		return none
	}
	return *s
}

func TestPickHeadSHAPrefersTopThenDiffRefs(t *testing.T) {
	assertEqual(t, derefOr(pickHeadSHA(ptr("aaa"), ptr("bbb")), "<nil>"), "aaa")
	assertEqual(t, derefOr(pickHeadSHA(nil, ptr("bbb")), "<nil>"), "bbb")
	assertEqual(t, derefOr(pickHeadSHA(ptr(""), ptr("bbb")), "<nil>"), "bbb")
	assertEqual(t, derefOr(pickHeadSHA(nil, nil), "<nil>"), "<nil>")
	assertEqual(t, derefOr(pickHeadSHA(ptr(""), ptr("")), "<nil>"), "<nil>")
}

func TestMRStatusParsesSHAFromBothShapes(t *testing.T) {
	for json_, want := range map[string]string{
		`{"state":"opened","sha":"deadbeef"}`:                    "deadbeef",
		`{"state":"opened","diff_refs":{"head_sha":"cafef00d"}}`: "cafef00d",
		`{"state":"opened"}`:                                     "<nil>",
	} {
		var m glMRStatus
		if err := json.Unmarshal([]byte(json_), &m); err != nil {
			t.Fatal(err)
		}
		assertEqual(t, derefOr(m.headSHA(), "<nil>"), want)
	}
}

func TestIssueStatisticsParsesCounts(t *testing.T) {
	var s glIssueStatistics
	if err := json.Unmarshal([]byte(`{"statistics":{"counts":{"all":42,"closed":10,"opened":32}}}`), &s); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, s.Statistics.Counts.All, 42)
	assertEqual(t, s.Statistics.Counts.Closed, 10)
	assertEqual(t, s.Statistics.Counts.Opened, 32)
}

func TestSquashOptionPrefersSquashUnlessNever(t *testing.T) {
	for _, opt := range []string{"always", "default_on", "default_off"} {
		assertEqual(t, resolveSquashFromOption(ptr(opt)), true)
	}
	assertEqual(t, resolveSquashFromOption(ptr("never")), false)
	assertEqual(t, resolveSquashFromOption(nil), false)
	assertEqual(t, resolveSquashFromOption(ptr("bogus")), false)
}

func TestMergeBlockedReasonFlagsBlockers(t *testing.T) {
	blocked := func(state string, draft bool, status *string) bool {
		return mergeBlockedReason(state, draft, status) != ""
	}
	assertEqual(t, blocked("closed", false, ptr("mergeable")), true)
	assertEqual(t, mergeBlockedReason("closed", false, nil), "Merge request is not open (state: closed)")
	assertEqual(t, blocked("opened", true, ptr("mergeable")), true)
	for _, s := range []string{"conflict", "cannot_be_merged", "discussions_not_resolved", "ci_must_pass", "not_approved"} {
		assertEqual(t, blocked("opened", false, ptr(s)), true)
	}
	assertEqual(t, blocked("opened", false, ptr("mergeable")), false)
	assertEqual(t, blocked("opened", false, nil), false)
}

func TestMapMergeErrorTranslatesHTTPCodes(t *testing.T) {
	msg := func(s string) string { return mapMergeError(errString(s)).Error() }
	assertEqual(t, strings.Contains(msg("glab api failed: HTTP 405"), "not mergeable"), true)
	assertEqual(t, strings.Contains(msg("glab api failed: HTTP 409"), "changed on the server"), true)
	assertEqual(t, strings.Contains(msg("glab api failed: HTTP 422"), "cannot be merged"), true)
	assertEqual(t, msg("some other error"), "some other error")
}

type errString string

func (e errString) Error() string { return string(e) }

func TestPctEncodeEncodesReserved(t *testing.T) {
	assertEqual(t, pctEncode("group/sub/repo"), "group%2Fsub%2Frepo")
	assertEqual(t, pctEncode("a b"), "a%20b")
	assertEqual(t, pctEncode("keep-_.~"), "keep-_.~")
}

func TestAuthorFallsBackToUnknown(t *testing.T) {
	assertEqual(t, mapAuthor(nil).Login, "unknown")
	assertEqual(t, mapAuthor(&glAuthor{}).Login, "unknown")
	assertEqual(t, mapAuthor(&glAuthor{Username: "alice"}).Login, "alice")
}
