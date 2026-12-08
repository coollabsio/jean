package gh

import (
	"os"
	"path/filepath"
	"testing"
)

const now uint64 = 1_000_000

func resetQuotaState(t *testing.T) {
	t.Helper()
	reset := func() {
		quotaMu.Lock()
		clear(quotas)
		quotaMu.Unlock()
		etagMu.Lock()
		clear(etags)
		etagMu.Unlock()
	}
	reset()
	t.Cleanup(reset)
}

func TestBackgroundWaitsInReserveUntilReset(t *testing.T) {
	book := quotaBook{}
	book.observe(Core, 5000, 500, now+600)
	if _, wait := book.backgroundWait(Core, now); wait {
		t.Fatal("10% left is not the reserve")
	}
	book.observe(Core, 5000, 499, now+600)
	if until, wait := book.backgroundWait(Core, now); !wait || until != now+600 {
		t.Fatalf("reserve: %d %v", until, wait)
	}
	if _, wait := book.backgroundWait(GraphQL, now); wait {
		t.Fatal("GraphQL is a separate quota")
	}
	if _, wait := book.backgroundWait(Core, now+600); wait {
		t.Fatal("reset passed")
	}
}

func TestOlderWindowDoesNotOverwriteNewerQuota(t *testing.T) {
	book := quotaBook{}
	book.observe(GraphQL, 5000, 4000, now+600)
	book.observe(GraphQL, 5000, 0, now-10)
	if _, wait := book.backgroundWait(GraphQL, now); wait {
		t.Fatal("stale window overwrote the quota")
	}
}

func TestFailurePauseUsesKnownResetThenMessageKind(t *testing.T) {
	book := quotaBook{}
	if _, paused := book.recordFailure(Core, "Could not resolve repository", now); paused {
		t.Fatal("not a rate limit")
	}
	if until, _ := book.recordFailure(GraphQL, "You have exceeded a secondary rate limit", now); until != now+secondaryLimitPauseSecs {
		t.Fatalf("secondary: %d", until)
	}
	if until, _ := book.recordFailure(Core, "API rate limit exceeded for user", now); until != now+fallbackPauseSecs {
		t.Fatalf("primary: %d", until)
	}

	book = quotaBook{}
	book.observe(Core, 5000, 0, now+120)
	if until, _ := book.recordFailure(Core, "API rate limit exceeded", now); until != now+120 {
		t.Fatalf("known reset: %d", until)
	}
	if until, wait := book.backgroundWait(Core, now+60); !wait || until != now+120 {
		t.Fatalf("paused: %d %v", until, wait)
	}
}

func TestParsesGhAPIIncludeOutput(t *testing.T) {
	r := parseRawResponse("HTTP/2.0 304 Not Modified\nEtag: \"abc\"\r\nX-Ratelimit-Remaining: 12\r\n\r\n{\"a\":1}")
	if r.status != 304 || r.headers["etag"] != `"abc"` || r.headers["x-ratelimit-remaining"] != "12" || r.body != `{"a":1}` {
		t.Fatalf("%+v", r)
	}
}

func TestDetectsGitHubRateLimitErrors(t *testing.T) {
	if !IsRateLimitError("gh issue list failed: API rate limit exceeded for user") ||
		!IsRateLimitError("You have exceeded a secondary rate limit") ||
		IsRateLimitError("Could not resolve repository") {
		t.Fatal("rate limit detection")
	}
}

func TestBackgroundRESTGetRevalidatesWithETagAndPausesOnRateLimit(t *testing.T) {
	_, binDir := isolate(t)
	resetQuotaState(t)
	argsLog := filepath.Join(binDir, "args.log")
	gh := filepath.Join(binDir, "gh")
	writeScript(t, gh, `echo "$@" >> '`+argsLog+`'
for a in "$@"; do
  case "$a" in
  'If-None-Match: "v1"') printf 'HTTP/2.0 304 Not Modified\r\nX-Ratelimit-Resource: core\r\n\r\n'; exit 1 ;;
  esac
done
printf 'HTTP/2.0 200 OK\r\nEtag: "v1"\r\nX-Ratelimit-Resource: core\r\nX-Ratelimit-Limit: 5000\r\nX-Ratelimit-Remaining: 4000\r\nX-Ratelimit-Reset: 9999999999\r\n\r\n{"n":1}'
`)
	cwd := t.TempDir()
	body, err := BackgroundRESTGet(gh, cwd, "", "repos/o/r/pulls/1", true)
	if err != nil || body != `{"n":1}` {
		t.Fatalf("first: %q %v", body, err)
	}
	body, err = BackgroundRESTGet(gh, cwd, "", "repos/o/r/pulls/1", true)
	if err != nil || body != `{"n":1}` {
		t.Fatalf("304 serves the cached body: %q %v", body, err)
	}
	if _, err := BackgroundRESTGet(gh, cwd, "ghe.example.com", "repos/o/r/pulls/1", false); err != nil {
		t.Fatal(err)
	}
	logged, _ := os.ReadFile(argsLog)
	want := "api -i repos/o/r/pulls/1\n" +
		"api -i -H If-None-Match: \"v1\" repos/o/r/pulls/1\n" +
		"api -i --hostname ghe.example.com repos/o/r/pulls/1\n"
	if string(logged) != want {
		t.Fatalf("gh args:\n%s", logged)
	}

	writeScript(t, gh, `printf 'HTTP/2.0 403 Forbidden\r\nX-Ratelimit-Resource: core\r\n\r\n{"message":"API rate limit exceeded"}'
echo "gh: API rate limit exceeded (HTTP 403)" >&2
exit 1
`)
	_, restErr := BackgroundRESTGet(gh, cwd, "", "repos/o/r/pulls/2", true)
	if restErr == nil || restErr.Status != 403 ||
		restErr.Message != `gh api repos/o/r/pulls/2 failed: gh: API rate limit exceeded (HTTP 403) {"message":"API rate limit exceeded"}` {
		t.Fatalf("rate limit error: %+v", restErr)
	}
	_, restErr = BackgroundRESTGet(gh, cwd, "", "repos/o/r/pulls/3", true)
	if restErr == nil || restErr.Status != 0 || !IsRateLimitError(restErr.Message) {
		t.Fatalf("paused request must not run: %+v", restErr)
	}
}
