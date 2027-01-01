package youtube

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const testKey = "synthetic-key-never-in-a-log"

// fake stands in for the API. The client still builds the real URL; only the
// connection goes to the local server.
type fake struct {
	t     *testing.T
	srv   *httptest.Server
	mu    sync.Mutex
	calls []*http.Request
	serve map[string]http.HandlerFunc
	clock time.Time
}

func newFake(t *testing.T) *fake {
	f := &fake{t: t, serve: map[string]http.HandlerFunc{}, clock: time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.serve[r.URL.Path](w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.calls = append(f.calls, r)
	f.mu.Unlock()
	if r.URL.Scheme != "https" || r.URL.Host != "www.googleapis.com" {
		f.t.Errorf("called %s", r.URL)
	}
	to := r.Clone(r.Context())
	to.URL.Scheme, to.URL.Host = "http", strings.TrimPrefix(f.srv.URL, "http://")
	return http.DefaultTransport.RoundTrip(to)
}

func (f *fake) client() *Client {
	return New(Config{APIKey: testKey, Transport: f, Now: func() time.Time { return f.clock }})
}

func (f *fake) body(path string, status int, body string) {
	f.serve["/youtube/v3/"+path] = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func captureLog(t *testing.T) *bytes.Buffer {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	return &buf
}

func id(n int) string { return fmt.Sprintf("AAAAAAAAA%02d", n) }

func searchBody(ids ...string) string {
	rows := []string{}
	for _, v := range ids {
		rows = append(rows, `{"id":{"videoId":"`+v+`"}}`)
	}
	return `{"items":[` + strings.Join(rows, ",") + `]}`
}

func videoRow(id, title, duration, privacy, rating string, embeddable bool) string {
	return fmt.Sprintf(`{"id":%q,"snippet":{"title":%q,"channelTitle":"Coach &amp; Co","description":"SECRET"},"contentDetails":{"duration":%q,"contentRating":{"ytRating":%q}},"status":{"privacyStatus":%q,"embeddable":%t}}`, id, title, duration, rating, privacy, embeddable)
}

func TestSearch_KeepsOrderAndDropsUnplayable(t *testing.T) {
	f := newFake(t)
	f.body("search", 200, searchBody(id(1), id(2), id(3), id(4), id(5), id(6), id(7), id(8)))
	// Out of order, with a private, a blocked, an age-restricted and a live one.
	f.body("videos", 200, `{"items":[`+strings.Join([]string{
		videoRow(id(8), "Eight", "PT8S", "public", "", true),
		videoRow(id(1), "One", "PT1M15S", "public", "", true),
		videoRow(id(2), "Two", "PT1M", "private", "", true),
		videoRow(id(3), "Three", "PT1M", "public", "", false),
		videoRow(id(4), "Four", "PT1M", "public", "ytAgeRestricted", true),
		videoRow(id(5), "Five", "P0D", "public", "", true),
		videoRow(id(6), "Six", "PT1H2M3S", "unlisted", "", true),
	}, ",")+`]}`)
	got, err := f.client().Search(context.Background(), 1, "  back   squat ")
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, v := range got {
		names = append(names, v.Title)
	}
	if strings.Join(names, " ") != "One Six Eight" || got[0].DurationSeconds != 75 || got[1].DurationSeconds != 3723 || got[0].Channel != "Coach & Co" {
		t.Fatalf("got %+v", got)
	}
	q := f.calls[0].URL.Query()
	for k, want := range map[string]string{"q": "back squat", "type": "video", "videoEmbeddable": "true", "videoSyndicated": "true", "safeSearch": "strict", "relevanceLanguage": "en", "maxResults": "15"} {
		if q.Get(k) != want {
			t.Errorf("%s = %q, want %q", k, q.Get(k), want)
		}
	}
	for _, r := range f.calls {
		if r.Header.Get("X-Goog-Api-Key") != testKey || strings.Contains(r.URL.String(), testKey) || r.URL.Query().Has("key") {
			t.Errorf("key not in the header alone: %s", r.URL.Path)
		}
	}
}

func TestSearch_StopsAtTen(t *testing.T) {
	f := newFake(t)
	ids, rows := []string{}, []string{}
	for i := 1; i <= 15; i++ {
		ids = append(ids, id(i))
		rows = append(rows, videoRow(id(i), "Row", "PT1M", "public", "", true))
	}
	f.body("search", 200, searchBody(ids...))
	f.body("videos", 200, `{"items":[`+strings.Join(rows, ",")+`]}`)
	got, err := f.client().Search(context.Background(), 1, "row")
	if err != nil || len(got) != 10 || got[0].ID != id(1) || got[9].ID != id(10) {
		t.Fatalf("got %d, %v", len(got), err)
	}
	if len(f.calls) != 2 || f.calls[0].URL.Query().Has("order") {
		t.Fatalf("calls = %d, want one search in YouTube's order and one lookup", len(f.calls))
	}
}

func TestSearch_ReadsViewsAndUploadTime(t *testing.T) {
	f := newFake(t)
	row := func(n int, snippet, statistics string) string {
		r := videoRow(id(n), "Row", "PT1M", "public", "", true)
		r = strings.Replace(r, `"snippet":{`, `"snippet":{`+snippet, 1)
		return strings.TrimSuffix(r, "}") + statistics + "}"
	}
	f.body("search", 200, searchBody(id(1), id(2), id(3), id(4), id(5), id(6)))
	f.body("videos", 200, `{"items":[`+strings.Join([]string{
		row(1, `"publishedAt":"2021-03-04T05:06:07Z",`, `,"statistics":{"viewCount":"1234567"}`),
		row(2, `"publishedAt":"2021-03-04T01:00:00-05:00",`, `,"statistics":{"viewCount":"0"}`),
		row(3, ``, ``),
		row(4, `"publishedAt":"soon",`, `,"statistics":{"viewCount":"lots"}`),
		row(5, `"publishedAt":5,`, `,"statistics":{"viewCount":"-1"}`),
		row(6, `"publishedAt":null,`, `,"statistics":{"viewCount":null}`),
	}, ",")+`]}`)
	c := f.client()
	for range 2 { // the second answer comes from memory
		got, err := c.Search(context.Background(), 1, "row")
		if err != nil || len(got) != 6 {
			t.Fatalf("got %d, %v", len(got), err)
		}
		if got[0].Views == nil || *got[0].Views != 1234567 || got[0].PublishedAt == nil || got[0].PublishedAt.Format(time.RFC3339) != "2021-03-04T05:06:07Z" {
			t.Errorf("first = %+v", got[0])
		}
		if got[1].Views == nil || *got[1].Views != 0 || got[1].PublishedAt.Format(time.RFC3339) != "2021-03-04T06:00:00Z" {
			t.Errorf("second = %+v", got[1])
		}
		for _, v := range got[2:] {
			if v.Views != nil || v.PublishedAt != nil {
				t.Errorf("%s: unknown must stay unknown: %+v", v.ID, v)
			}
		}
	}
	if len(f.calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(f.calls))
	}
	q := f.calls[1].URL.Query()
	if q.Get("part") != "snippet,contentDetails,status,statistics" {
		t.Errorf("part = %s", q.Get("part"))
	}
	for _, never := range []string{"description", "tags", "thumbnails", "comment", "like", "statistics(", "statistics,"} {
		if strings.Contains(q.Get("fields"), never) {
			t.Errorf("fields asks for %s: %s", never, q.Get("fields"))
		}
	}
}

func TestSearch_CachesForADay(t *testing.T) {
	f := newFake(t)
	f.body("search", 200, searchBody())
	c := f.client()
	for _, q := range []string{"Back Squat", "back  squat", " BACK SQUAT "} {
		if got, err := c.Search(context.Background(), 1, q); err != nil || got == nil || len(got) != 0 {
			t.Fatalf("%q: %v, %v", q, got, err)
		}
	}
	if len(f.calls) != 1 { // no ids, so no videos.list either
		t.Fatalf("calls = %d, want 1", len(f.calls))
	}
	f.clock = f.clock.Add(24 * time.Hour)
	if _, err := c.Search(context.Background(), 1, "back squat"); err != nil || len(f.calls) != 2 {
		t.Fatalf("calls = %d, %v; want a fresh search after a day", len(f.calls), err)
	}
}

func TestSearch_LimitsEachUser(t *testing.T) {
	f := newFake(t)
	f.body("search", 200, searchBody())
	c := f.client()
	ask := func(user int64, n int) error {
		_, err := c.Search(context.Background(), user, fmt.Sprintf("lift %d", n))
		return err
	}
	for i := 0; i < 10; i++ {
		if err := ask(1, i); err != nil {
			t.Fatal(err)
		}
	}
	var limited *LimitError
	if err := ask(1, 99); !errors.As(err, &limited) || limited.Daily || !limited.Until.Equal(f.clock.Add(time.Minute)) {
		t.Fatalf("11th search: %v", err)
	}
	if err := ask(1, 0); err != nil {
		t.Fatalf("a remembered search should still answer: %v", err)
	}
	if err := ask(2, 100); err != nil {
		t.Fatalf("another user: %v", err)
	}
	f.clock = f.clock.Add(time.Minute)
	if err := ask(1, 99); err != nil {
		t.Fatalf("a minute later: %v", err)
	}
}

func TestQuotaStopsUntilPacificMidnight(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"classic":    {403, `{"error":{"errors":[{"reason":"quotaExceeded","message":"` + testKey + `"}]}}`},
		"own bucket": {429, `{"error":{"status":"RESOURCE_EXHAUSTED","errors":[{"reason":"rateLimitExceeded"}],"details":[{"reason":"RATE_LIMIT_EXCEEDED","metadata":{"quota_unit":"1/d/{project}"}}]}}`},
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureLog(t)
			f := newFake(t)
			f.body("search", tc.status, tc.body)
			c := f.client()
			want := time.Date(2026, 7, 2, 7, 0, 0, 0, time.UTC) // midnight PDT
			for i := 0; i < 3; i++ {
				_, err := c.Search(context.Background(), int64(i), fmt.Sprintf("lift %d", i))
				var limited *LimitError
				if !errors.As(err, &limited) || !limited.Daily || !limited.Until.Equal(want) {
					t.Fatalf("search %d: %v", i, err)
				}
			}
			if len(f.calls) != 1 {
				t.Fatalf("calls = %d, want 1: the stop must hold", len(f.calls))
			}
			// Lookups have their own quota.
			f.body("videos", 200, `{"items":[]}`)
			if _, err := c.Lookup(context.Background(), []string{id(1)}); err != nil {
				t.Fatalf("lookup: %v", err)
			}
			f.clock = want
			f.body("search", 200, searchBody())
			if _, err := c.Search(context.Background(), 1, "lift"); err != nil {
				t.Fatalf("after the reset: %v", err)
			}
			if strings.Contains(logs.String(), testKey) {
				t.Errorf("log holds YouTube's message: %s", logs)
			}
		})
	}
}

// A search is scarce, so a failed lookup must not spend another one.
func TestFailedLookupKeepsTheSearch(t *testing.T) {
	f := newFake(t)
	f.body("search", 200, searchBody(id(1)))
	f.body("videos", 500, `{}`)
	c := f.client()
	searches := func() (n int) {
		for _, r := range f.calls {
			if strings.HasSuffix(r.URL.Path, "/search") {
				n++
			}
		}
		return n
	}
	for i := 0; i < 3; i++ {
		if _, err := c.Search(context.Background(), 1, "lift"); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("err = %v", err)
		}
	}
	f.body("videos", 403, `{"error":{"errors":[{"reason":"quotaExceeded"}]}}`)
	var limited *LimitError
	for _, q := range []string{"lift", "lift", "another lift"} {
		if _, err := c.Search(context.Background(), 1, q); !errors.As(err, &limited) || !limited.Daily {
			t.Fatalf("%s: err = %v", q, err)
		}
	}
	f.clock = limited.Until
	f.body("videos", 200, `{"items":[`+videoRow(id(1), "One", "PT1M", "public", "", true)+`]}`)
	if got, err := c.Search(context.Background(), 1, "lift"); err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
	if searches() != 1 {
		t.Fatalf("searches = %d, want 1", searches())
	}
}

func TestSameSearchAtOnceSpendsOne(t *testing.T) {
	f := newFake(t)
	f.body("search", 200, searchBody())
	c := f.client()
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Search(context.Background(), int64(i), "lift"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if len(f.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(f.calls))
	}
}

func TestShortPauseDoesNotShortenTheDailyStop(t *testing.T) {
	c := newFake(t).client()
	daily := c.refused(searchCalls, 403, []byte(`{"error":{"errors":[{"reason":"quotaExceeded"}]}}`))
	_ = c.refused(searchCalls, 429, nil)
	_, err := c.Search(context.Background(), 1, "lift")
	if err == nil || err.Error() != daily.Error() {
		t.Fatalf("err = %v, want %v", err, daily)
	}
}

func TestNextQuotaReset(t *testing.T) {
	for now, want := range map[string]string{
		"2026-07-01T12:00:00Z": "2026-07-02T07:00:00Z",
		"2026-07-01T06:59:00Z": "2026-07-01T07:00:00Z",
		"2026-12-01T12:00:00Z": "2026-12-02T08:00:00Z",
		"2027-03-14T09:00:00Z": "2027-03-15T07:00:00Z", // clocks go forward that day
		"2027-11-07T08:00:00Z": "2027-11-08T08:00:00Z", // and back
	} {
		at, _ := time.Parse(time.RFC3339, now)
		if got := nextQuotaReset(at).UTC().Format(time.RFC3339); got != want {
			t.Errorf("%s: %s, want %s", now, got, want)
		}
	}
}

func TestShortRateLimitPausesOneMinute(t *testing.T) {
	f := newFake(t)
	f.body("search", 429, `{}`)
	c := f.client()
	_, err := c.Search(context.Background(), 1, "lift")
	var limited *LimitError
	if !errors.As(err, &limited) || limited.Daily || !limited.Until.Equal(f.clock.Add(time.Minute)) {
		t.Fatalf("err = %v", err)
	}
}

// The evidence the spec asks for: the key and the search text stay out of
// logs and errors on a timeout, a refusal and a server error.
func TestFailuresKeepTheKeyOutOfLogsAndErrors(t *testing.T) {
	const query = "squat private words"
	for name, serve := range map[string]http.HandlerFunc{
		"timeout": func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
		"403": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(403)
			fmt.Fprintf(w, `{"error":{"message":"bad key %s","errors":[{"reason":"bad %s"}]}}`, r.Header.Get("X-Goog-Api-Key"), testKey)
		},
		"500": func(w http.ResponseWriter, r *http.Request) { http.Error(w, r.Header.Get("X-Goog-Api-Key"), 500) },
		"redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://example.com/", http.StatusFound)
		},
		"too big":  func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(bytes.Repeat([]byte(" "), maxBody+1)) },
		"not json": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>"+testKey) },
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureLog(t)
			f := newFake(t)
			f.serve["/youtube/v3/search"] = serve
			c := f.client()
			if c.http.Timeout != 5*time.Second {
				t.Errorf("timeout = %s", c.http.Timeout)
			}
			c.http.Timeout = 200 * time.Millisecond
			_, err := c.Search(context.Background(), 1, query)
			want := ErrUnavailable
			if name == "403" {
				want = ErrRefused
			}
			if !errors.Is(err, want) {
				t.Fatalf("err = %v, want %v", err, want)
			}
			if logs.Len() == 0 {
				t.Error("nothing logged")
			}
			for _, out := range []string{logs.String(), err.Error(), fmt.Sprintf("%+v", err)} {
				for _, secret := range []string{testKey, "private", url.QueryEscape(query)} {
					if strings.Contains(out, secret) {
						t.Errorf("%q leaked in %q", secret, out)
					}
				}
			}
			if len(f.calls) != 1 {
				t.Errorf("calls = %d, want no retry", len(f.calls))
			}
		})
	}
}

func TestNoKeyMakesNoCall(t *testing.T) {
	f := newFake(t)
	for _, c := range []*Client{nil, New(Config{Transport: f}), New(Config{APIKey: "  ", Transport: f})} {
		if c.Configured() {
			t.Error("configured without a key")
		}
		if _, err := c.Search(context.Background(), 1, "squat"); !errors.Is(err, ErrNotConfigured) {
			t.Errorf("search: %v", err)
		}
		if _, err := c.Lookup(context.Background(), []string{id(1)}); !errors.Is(err, ErrNotConfigured) {
			t.Errorf("lookup: %v", err)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %d", len(f.calls))
	}
}

func TestCacheStaysBounded(t *testing.T) {
	c := newFake(t).client()
	for i := 0; i < cacheMax+20; i++ {
		c.remember(fmt.Sprint(i), cached{})
	}
	if len(c.cache) > cacheMax {
		t.Fatalf("cache holds %d", len(c.cache))
	}
}

func TestCleanText(t *testing.T) {
	for raw, want := range map[string]string{
		"Squat &amp; Press":       "Squat & Press",
		"&amp;lt;b&amp;gt;":       "&lt;b&gt;", // once
		"<script>x</script>":      "<script>x</script>",
		"a\u202eb\u2066c\u200fd":  "abcd",
		"a\x00b\x1b[31m\nc\td":    "ab[31m c d",
		"ok\U000E0041\U000E0042":  "ok", // invisible tag characters
		"bad \xff utf8":           "bad utf8",
		"👩\u200d🦰 lifts":          "👩\u200d🦰 lifts",
		strings.Repeat("é", 120):  strings.Repeat("é", 120),
		strings.Repeat("é", 121):  strings.Repeat("é", 119) + "…",
		"&#x202e;entity reversal": "entity reversal",
	} {
		if got := cleanText(raw); got != want {
			t.Errorf("cleanText(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestDurationSeconds(t *testing.T) {
	for raw, want := range map[string]int{"PT15S": 15, "PT2M": 120, "PT1H2M3S": 3723, "P1DT1S": 86401, "P0D": 0, "": 0, "soon": 0} {
		if got := durationSeconds(raw); got != want {
			t.Errorf("%q = %d, want %d", raw, got, want)
		}
	}
}
