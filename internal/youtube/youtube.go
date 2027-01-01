// Package youtube finds and checks YouTube videos through the YouTube Data
// API v3 (ADR 033).
//
// It calls one fixed host and follows no redirect, and callers pass it search
// text or video ids, never a URL. The API key travels in a request header, so
// it is in no URL and therefore in no *url.Error. Titles and channel names are
// written by strangers: they are cleaned and capped here, and descriptions,
// tags and comments are never requested.
package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	apiBase     = "https://www.googleapis.com/youtube/v3/"
	callTimeout = 5 * time.Second
	maxBody     = 1 << 20

	searchAsk  = 15 // asked for, because some are dropped; one call at any size
	searchKeep = 10
	maxLookup  = 50 // ids in one videos.list call
	maxTextLen = 120
	cacheFor   = 24 * time.Hour
	cacheMax   = 500
	userPerMin = 10
	burstPause = time.Minute

	// The two API methods used. Each has its own daily quota.
	searchCalls = "search"
	videoCalls  = "videos"
)

var (
	// ErrNotConfigured means no API key is set.
	ErrNotConfigured = errors.New("youtube: no API key")
	// ErrUnavailable means YouTube did not give a usable answer.
	ErrUnavailable = errors.New("youtube: unavailable")
	// ErrRefused means YouTube turned the request down for a reason other than
	// quota, which in practice is a wrong, restricted or switched-off API key.
	ErrRefused = errors.New("youtube: request refused")
)

// LimitError means no call was made, or YouTube refused it, until Until.
type LimitError struct {
	Until time.Time
	Daily bool // the day's quota is spent; otherwise a short pause
}

func (e *LimitError) Error() string { return "youtube: limited until " + e.Until.Format(time.RFC3339) }

// Video is one YouTube video. Problem says why it can't be a form video, and
// is empty when it can.
type Video struct {
	ID              string
	Title           string
	Channel         string
	DurationSeconds int        // 0 for a live stream
	Views           *int64     // nil when YouTube doesn't say
	PublishedAt     *time.Time // UTC; nil when YouTube doesn't say
	Problem         string
}

// Config configures a Client.
type Config struct {
	APIKey string
	// Transport replaces the network in tests.
	Transport http.RoundTripper
	// Now replaces the clock in tests.
	Now func() time.Time
}

// Client calls the API. It is safe for concurrent use. Its cache, limits and
// quota stops live in memory, so a restart clears them.
type Client struct {
	key  string
	http *http.Client
	now  func() time.Time

	searching sync.Mutex // held through a search; taken before mu

	mu      sync.Mutex
	cache   map[string]cached
	stopped map[string]LimitError // by kind of call; each has its own quota
	users   map[int64][]time.Time // recent searches per user
}

// cached is one answered search. videos is nil until its lookup has worked.
type cached struct {
	ids    []string
	videos []Video
	until  time.Time
}

// New returns a client. With no key, every call returns ErrNotConfigured.
func New(cfg Config) *Client {
	c := &Client{
		key: strings.TrimSpace(cfg.APIKey),
		http: &http.Client{
			Transport: cfg.Transport,
			Timeout:   callTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		now:     cfg.Now,
		cache:   map[string]cached{},
		stopped: map[string]LimitError{},
		users:   map[int64][]time.Time{},
	}
	if c.now == nil {
		c.now = time.Now
	}
	return c
}

// Configured reports whether a key is set. A nil client is not configured.
func (c *Client) Configured() bool { return c != nil && c.key != "" }

// Search returns up to ten playable videos in YouTube's order. The same
// query is answered from memory for a day.
func (c *Client) Search(ctx context.Context, userID int64, query string) ([]Video, error) {
	if !c.Configured() {
		return nil, ErrNotConfigured
	}
	// One search at a time, so two people asking the same thing spend one. A
	// caller that hangs up doesn't waste a search already paid for.
	c.searching.Lock()
	defer c.searching.Unlock()
	ctx = context.WithoutCancel(ctx)

	query = strings.Join(strings.Fields(query), " ")
	cacheKey := strings.ToLower(query)
	known, hit, err := c.admit(userID, cacheKey)
	if err != nil {
		return nil, err
	}
	if !hit {
		if known.ids, err = c.searchIDs(ctx, query); err != nil {
			return nil, err
		}
		c.remember(cacheKey, known)
	}
	if known.videos == nil {
		// Also reached when an earlier lookup failed: only it is repeated.
		byID, err := c.Lookup(ctx, known.ids)
		if err != nil {
			return nil, err
		}
		known.videos = []Video{}
		for _, id := range known.ids {
			// A length of 0 is a live stream, which has no start to come back to.
			if v, ok := byID[id]; ok && v.Problem == "" && v.DurationSeconds > 0 && len(known.videos) < searchKeep {
				known.videos = append(known.videos, v)
			}
		}
		c.remember(cacheKey, known)
	}
	return append([]Video{}, known.videos...), nil
}

func (c *Client) searchIDs(ctx context.Context, query string) ([]string, error) {
	var found struct {
		Items []struct {
			ID struct {
				VideoID string `json:"videoId"`
			} `json:"id"`
		} `json:"items"`
	}
	err := c.get(ctx, searchCalls, url.Values{
		"part": {"id"}, "q": {query}, "type": {"video"},
		"videoEmbeddable": {"true"}, "videoSyndicated": {"true"},
		"safeSearch": {"strict"}, "relevanceLanguage": {"en"},
		"maxResults": {strconv.Itoa(searchAsk)}, "fields": {"items(id/videoId)"},
	}, &found)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(found.Items))
	for _, item := range found.Items {
		ids = append(ids, item.ID.VideoID)
	}
	return ids, nil
}

// Lookup reads the named videos. An id missing from the result does not exist
// or is private.
func (c *Client) Lookup(ctx context.Context, ids []string) (map[string]Video, error) {
	if !c.Configured() {
		return nil, ErrNotConfigured
	}
	want := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if idPattern.MatchString(id) && !seen[id] {
			seen[id] = true
			want = append(want, id)
		}
	}
	out := map[string]Video{}
	if len(want) == 0 {
		return out, nil
	}
	if len(want) > maxLookup {
		return nil, fmt.Errorf("youtube: %d ids in one lookup", len(want))
	}
	var got struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title   string `json:"title"`
				Channel string `json:"channelTitle"`
				// Raw, so that an odd value loses itself and not the whole answer.
				Published json.RawMessage `json:"publishedAt"`
			} `json:"snippet"`
			Details struct {
				Duration string `json:"duration"`
				Rating   struct {
					YouTube string `json:"ytRating"`
				} `json:"contentRating"`
			} `json:"contentDetails"`
			Status struct {
				Privacy    string `json:"privacyStatus"`
				Embeddable bool   `json:"embeddable"`
			} `json:"status"`
			Statistics struct {
				Views json.RawMessage `json:"viewCount"`
			} `json:"statistics"`
		} `json:"items"`
	}
	err := c.get(ctx, videoCalls, url.Values{
		"part": {"snippet,contentDetails,status,statistics"}, "id": {strings.Join(want, ",")},
		"fields": {"items(id,snippet(title,channelTitle,publishedAt),contentDetails(duration,contentRating/ytRating),status(privacyStatus,embeddable),statistics/viewCount)"},
	}, &got)
	if err != nil {
		return nil, err
	}
	for _, item := range got.Items {
		if !seen[item.ID] {
			continue
		}
		v := Video{
			ID: item.ID, Title: cleanText(item.Snippet.Title), Channel: cleanText(item.Snippet.Channel),
			DurationSeconds: durationSeconds(item.Details.Duration),
			Views:           viewCount(item.Statistics.Views), PublishedAt: publishedAt(item.Snippet.Published),
		}
		switch {
		case item.Status.Privacy == "private":
			v.Problem = "is a private video"
		case !item.Status.Embeddable:
			v.Problem = "can't be played outside YouTube"
		case item.Details.Rating.YouTube == "ytAgeRestricted":
			v.Problem = "is age-restricted"
		}
		out[item.ID] = v
	}
	return out, nil
}

// admit answers from the cache, or counts a search against the user's limit.
// A search is useless without the lookup after it, so a stop on either one
// refuses it before it is spent.
func (c *Client) admit(userID int64, cacheKey string) (cached, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if hit, ok := c.cache[cacheKey]; ok && now.Before(hit.until) {
		return hit, true, nil
	}
	for _, kind := range []string{searchCalls, videoCalls} {
		if stop, ok := c.stopped[kind]; ok && now.Before(stop.Until) {
			return cached{}, false, &stop
		}
	}
	recent := c.users[userID][:0]
	for _, at := range c.users[userID] {
		if now.Sub(at) < time.Minute {
			recent = append(recent, at)
		}
	}
	if len(recent) >= userPerMin {
		c.users[userID] = recent
		return cached{}, false, &LimitError{Until: recent[0].Add(time.Minute)}
	}
	c.users[userID] = append(recent, now)
	return cached{}, false, nil
}

func (c *Client) remember(cacheKey string, entry cached) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.cache) >= cacheMax {
		oldest := ""
		for k, v := range c.cache {
			if !now.Before(v.until) {
				delete(c.cache, k)
			} else if oldest == "" || v.until.Before(c.cache[oldest].until) {
				oldest = k
			}
		}
		if len(c.cache) >= cacheMax {
			delete(c.cache, oldest)
		}
	}
	entry.until = now.Add(cacheFor)
	c.cache[cacheKey] = entry
}

// get makes one call and decodes its answer. Nothing it logs or returns holds
// the key, the query, or YouTube's own text.
func (c *Client) get(ctx context.Context, kind string, params url.Values, into any) error {
	c.mu.Lock()
	stop, ok := c.stopped[kind]
	c.mu.Unlock()
	if ok && c.now().Before(stop.Until) {
		return &stop
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+kind+"?"+params.Encode(), nil)
	if err != nil {
		return fmt.Errorf("%w: bad request", ErrUnavailable)
	}
	req.Header.Set("X-Goog-Api-Key", c.key)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		// Drop the *url.Error wrapper: its text repeats the query.
		var wrapped *url.Error
		if errors.As(err, &wrapped) {
			err = wrapped.Err
		}
		log.Printf("youtube: %s call failed: %T timeout=%t", kind, err, wrapped != nil && wrapped.Timeout())
		return fmt.Errorf("%w: no answer", ErrUnavailable)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		log.Printf("youtube: %s answer unreadable or over %d bytes", kind, maxBody)
		return fmt.Errorf("%w: unreadable answer", ErrUnavailable)
	}
	if resp.StatusCode != http.StatusOK {
		return c.refused(kind, resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, into); err != nil {
		log.Printf("youtube: %s answer is not the expected JSON", kind)
		return fmt.Errorf("%w: unreadable answer", ErrUnavailable)
	}
	return nil
}

// refused turns an error answer into a stop, when it is about quota, or into
// ErrRefused or ErrUnavailable.
func (c *Client) refused(kind string, status int, body []byte) error {
	var got struct {
		Error struct {
			Status string `json:"status"`
			Errors []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
			Details []struct {
				Reason   string            `json:"reason"`
				Metadata map[string]string `json:"metadata"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &got)
	reason, daily, burst := got.Error.Status, false, status == http.StatusTooManyRequests
	for _, e := range got.Error.Errors {
		reason = e.Reason
		switch e.Reason {
		case "quotaExceeded", "dailyLimitExceeded":
			daily = true
		case "rateLimitExceeded", "userRateLimitExceeded":
			burst = true
		}
	}
	// A method with its own daily bucket answers rateLimitExceeded too, and
	// says which limit it was here.
	for _, d := range got.Error.Details {
		if strings.HasPrefix(d.Metadata["quota_unit"], "1/d/") || strings.Contains(d.Metadata["quota_limit"], "PerDay") {
			daily = true
		}
	}
	if !reasonPattern.MatchString(reason) {
		reason = "unknown"
	}
	log.Printf("youtube: %s refused: status=%d reason=%s", kind, status, reason)
	if !daily && !burst {
		if status >= 400 && status < 500 {
			return ErrRefused
		}
		return fmt.Errorf("%w: refused", ErrUnavailable)
	}
	now := c.now()
	stop := LimitError{Until: now.Add(burstPause)}
	if daily {
		stop = LimitError{Until: nextQuotaReset(now), Daily: true}
	}
	c.mu.Lock()
	if old := c.stopped[kind]; old.Until.After(stop.Until) {
		stop = old // a short pause never shortens the daily stop
	}
	c.stopped[kind] = stop
	c.mu.Unlock()
	return &stop
}

// nextQuotaReset is the next midnight in California, when quotas start again.
func nextQuotaReset(now time.Time) time.Time {
	pacific, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		pacific = time.FixedZone("PST", -8*3600) // no time zone data: at most an hour late
	}
	y, m, d := now.In(pacific).Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, pacific)
}

var (
	idPattern       = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	reasonPattern   = regexp.MustCompile(`^[A-Za-z_]{1,60}$`)
	durationPattern = regexp.MustCompile(`^P(?:(\d{1,4})D)?(?:T(?:(\d{1,4})H)?(?:(\d{1,4})M)?(?:(\d{1,6})S)?)?$`)
)

// durationSeconds reads an ISO 8601 duration such as PT1M15S. Unreadable is 0.
func durationSeconds(raw string) int {
	m := durationPattern.FindStringSubmatch(raw)
	if m == nil {
		return 0
	}
	total := 0
	for i, unit := range []int{86400, 3600, 60, 1} {
		n, _ := strconv.Atoi(m[i+1])
		total += n * unit
	}
	return total
}

// viewCount reads a count, which YouTube sends as a string. nil is unknown,
// which is not the same as 0.
func viewCount(raw json.RawMessage) *int64 {
	n, err := strconv.ParseInt(strings.Trim(string(raw), `"`), 10, 64)
	if err != nil || n < 0 {
		return nil
	}
	return &n
}

// publishedAt reads an upload time. nil is unknown.
func publishedAt(raw json.RawMessage) *time.Time {
	at, err := time.Parse(time.RFC3339, strings.Trim(string(raw), `"`))
	if err != nil {
		return nil
	}
	at = at.UTC()
	return &at
}

// cleanText makes a stranger's title safe to show as plain text: entities
// decoded once, no control, direction-changing or invisible characters, one
// line, at most 120 characters.
func cleanText(raw string) string {
	text := strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case r == '\u200d': // joins emoji
			return r
		case unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs), r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, html.UnescapeString(raw))
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > maxTextLen {
		text = strings.TrimSpace(string(runes[:maxTextLen-1])) + "…"
	}
	return text
}
