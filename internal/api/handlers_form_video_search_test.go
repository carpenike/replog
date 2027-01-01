package api

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/carpenike/replog/internal/middleware"
	"github.com/carpenike/replog/internal/youtube"
)

// fakeYouTube answers as the API would, without a network.
type fakeYouTube struct {
	searches []string
	videos   string // items of videos.list
	status   int
	body     string // for a status other than 200
}

func (f *fakeYouTube) RoundTrip(r *http.Request) (*http.Response, error) {
	rr := httptest.NewRecorder()
	if f.status != 0 {
		rr.WriteHeader(f.status)
		_, _ = io.WriteString(rr, f.body)
	} else if strings.HasSuffix(r.URL.Path, "/search") {
		f.searches = append(f.searches, r.URL.RawQuery)
		_, _ = io.WriteString(rr, `{"items":[{"id":{"videoId":"AAAAAAAAAA1"}}]}`)
	} else {
		_, _ = io.WriteString(rr, `{"items":[`+f.videos+`]}`)
	}
	return rr.Result(), nil
}

const fakeVideoRow = `{"id":"AAAAAAAAAA1","snippet":{"title":"Squat &amp; brace","channelTitle":"Sample Channel"},"contentDetails":{"duration":"PT1M40S"},"status":{"privacyStatus":"public","embeddable":true}}`

func (fx formVideoFixture) withYouTube(f *fakeYouTube) {
	fx.env.Handlers.YouTube = youtube.New(youtube.Config{APIKey: "synthetic", Transport: f})
}

func TestFormVideoSearch(t *testing.T) {
	fx := newFormVideoFixture(t)
	yt := &fakeYouTube{videos: fakeVideoRow}
	fx.withYouTube(yt)
	cookies := fx.env.loginAs(t, fx.coach)
	web := fmt.Sprintf("/api/exercises/%d/form-videos", fx.squat.ID)
	coach := fmt.Sprintf("/api/athletes/%d/coach/exercises/%d/form-videos", fx.athlete.ID, fx.squat.ID)

	rr := fx.env.do(t, "GET", web, "", cookies)
	requireStatus(t, rr, http.StatusOK)
	var got FormVideoSearchResponse
	decodeJSON(t, rr, &got)
	want := FormVideo{VideoID: "AAAAAAAAAA1", URL: "https://www.youtube.com/watch?v=AAAAAAAAAA1", Title: "Squat & brace", Channel: "Sample Channel", DurationSeconds: 100}
	if got.Query != "Back Squat proper form" || got.Source != "YouTube" || got.Returned != 1 || len(got.Videos) != 1 || got.Videos[0] != want {
		t.Fatalf("got %+v", got)
	}
	if body := rr.Body.String(); !strings.Contains(body, `"view_count":null`) || !strings.Contains(body, `"published_at":null`) {
		t.Fatalf("unknown facts must be null: %s", body)
	}

	// Both routes give the facts when YouTube does.
	yt.videos = strings.NewReplacer(`"snippet":{`, `"snippet":{"publishedAt":"2021-03-04T05:06:07Z",`, `"status":`, `"statistics":{"viewCount":"1234567"},"status":`).Replace(fakeVideoRow)
	for _, rr := range []*httptest.ResponseRecorder{
		fx.env.do(t, "GET", web+"?q=with+facts", "", cookies),
		fx.env.serveBearer(t, "GET", coach+"?q=with+facts", fx.token, "", nil),
	} {
		requireStatus(t, rr, http.StatusOK)
		if body := rr.Body.String(); !strings.Contains(body, `"view_count":1234567`) || !strings.Contains(body, `"published_at":"2021-03-04T05:06:07Z"`) {
			t.Fatalf("facts missing: %s", body)
		}
	}
	yt.searches = yt.searches[:1]

	requireStatus(t, fx.env.serveBearer(t, "GET", coach+"?q="+url.QueryEscape("high bar squat"), fx.token, "", nil), http.StatusOK)
	if len(yt.searches) != 2 {
		t.Fatalf("searches = %d", len(yt.searches))
	}
	for _, sent := range yt.searches { // the athlete is not YouTube's business
		if strings.Contains(sent, "Athlete") {
			t.Errorf("athlete sent to YouTube: %s", sent)
		}
	}
	requireStatus(t, fx.env.do(t, "GET", web+"?q="+strings.Repeat("a", 101), "", cookies), http.StatusBadRequest)
	requireStatus(t, fx.env.do(t, "GET", "/api/exercises/99999/form-videos", "", cookies), http.StatusNotFound)
}

func TestFormVideoSearch_Access(t *testing.T) {
	fx := newFormVideoFixture(t)
	yt := &fakeYouTube{videos: fakeVideoRow}
	fx.withYouTube(yt)
	env := fx.env
	kid := env.createUser(t, "kid", false, false)
	if _, err := env.DB.Exec(`UPDATE users SET athlete_id = ? WHERE id = ?`, fx.athlete.ID, kid.ID); err != nil {
		t.Fatal(err)
	}
	other := env.createUser(t, "other", true, false)
	web := fmt.Sprintf("/api/exercises/%d/form-videos", fx.squat.ID)
	coach := fmt.Sprintf("/api/athletes/%d/coach/exercises/%d/form-videos", fx.athlete.ID, fx.squat.ID)

	requireStatus(t, env.do(t, "GET", web, "", nil), http.StatusUnauthorized)
	requireStatus(t, env.do(t, "GET", web, "", env.loginAs(t, kid)), http.StatusForbidden)
	requireStatus(t, env.do(t, "GET", coach, "", env.loginAs(t, kid)), http.StatusForbidden)
	requireStatus(t, env.do(t, "GET", coach, "", env.loginAs(t, other)), http.StatusForbidden)
	requireStatus(t, env.serveBearer(t, "GET", web, fx.token, "", nil), http.StatusForbidden)
	t.Setenv(middleware.OnBehalfCredentialEnv, testOnBehalfCredential)
	requireStatus(t, doOnBehalf(t, env, "GET", web, testOnBehalfCredential, fx.coach.Email.String, nil), http.StatusForbidden)
	if len(yt.searches) != 0 {
		t.Fatalf("a refused caller spent %d searches", len(yt.searches))
	}
	requireStatus(t, doOnBehalf(t, env, "GET", coach, testOnBehalfCredential, fx.coach.Email.String, nil), http.StatusOK)
}

func TestFormVideoSearch_SaysWhyThereIsNoAnswer(t *testing.T) {
	fx := newFormVideoFixture(t)
	cookies := fx.env.loginAs(t, fx.coach)
	web := fmt.Sprintf("/api/exercises/%d/form-videos", fx.squat.ID)
	for name, tc := range map[string]struct {
		yt      *fakeYouTube
		status  int
		message string
		reason  string
	}{
		"no key":  {nil, 503, "form video search is not configured", "not_configured"},
		"quota":   {&fakeYouTube{status: 403, body: `{"error":{"errors":[{"reason":"quotaExceeded"}]}}`}, 429, "out of form video searches until ", "quota"},
		"burst":   {&fakeYouTube{status: 429, body: `{}`}, 429, "too many form video searches", "rate_limit"},
		"bad key": {&fakeYouTube{status: 400, body: `{"error":{"errors":[{"reason":"badRequest"}]}}`}, 503, "YouTube refused the search", "refused"},
		"down":    {&fakeYouTube{status: 500}, 503, "YouTube did not answer", "unreachable"},
	} {
		t.Run(name, func(t *testing.T) {
			fx.env.Handlers.YouTube = nil
			if tc.yt != nil {
				fx.withYouTube(tc.yt)
			}
			rr := fx.env.do(t, "GET", web, "", cookies)
			requireStatus(t, rr, tc.status)
			var got APIError
			decodeJSON(t, rr, &got)
			if !strings.HasPrefix(got.Error, tc.message) || got.Details["reason"] != tc.reason {
				t.Fatalf("got %+v", got)
			}
			if limited := tc.status == 429; limited != (got.Details["retry_at"] != "") || limited != (rr.Header().Get("Retry-After") != "") {
				t.Fatalf("retry time: %+v, %q", got.Details, rr.Header().Get("Retry-After"))
			}
		})
	}
}

func TestCoachExerciseVideos_PreviewChecksYouTube(t *testing.T) {
	fx := newFormVideoFixture(t)
	yt := &fakeYouTube{videos: fakeVideoRow}
	fx.withYouTube(yt)
	link := "https://youtu.be/AAAAAAAAAA1"

	p := fx.preview(t, fmt.Sprintf(`[{"exercise_id":%d,"url":"%s?t=99"},{"exercise_id":%d,"url":null}]`, fx.squat.ID, link, fx.press.ID))
	check := p.Items[0].Check
	if check == nil || check.Status != "verified" || check.Reason != nil || deref(check.Title) != "Squat & brace" || deref(check.Channel) != "Sample Channel" || *check.DurationSeconds != 100 || p.Items[1].Check != nil {
		t.Fatalf("items = %+v", p.Items)
	}

	for name, tc := range map[string]struct{ item, videos, field string }{
		"missing":              {`"url":"` + link + `"`, "", "items[1].url"},
		"private":              {`"url":"` + link + `"`, strings.Replace(fakeVideoRow, "public", "private", 1), "items[1].url"},
		"not embeddable":       {`"url":"` + link + `"`, strings.Replace(fakeVideoRow, "true", "false", 1), "items[1].url"},
		"age-restricted":       {`"url":"` + link + `"`, strings.Replace(fakeVideoRow, `"PT1M40S"`, `"PT1M40S","contentRating":{"ytRating":"ytAgeRestricted"}`, 1), "items[1].url"},
		"link starts too late": {`"url":"` + link + `?t=100"`, fakeVideoRow, "items[1].url"},
		"start too late":       {`"url":"` + link + `","start_seconds":100`, fakeVideoRow, "items[1].start_seconds"},
	} {
		t.Run(name, func(t *testing.T) {
			yt.videos = tc.videos
			body := fmt.Sprintf(`{"items":[{"exercise_id":%d,"url":null},{"exercise_id":%d,%s}]}`, fx.press.ID, fx.squat.ID, tc.item)
			rr := fx.env.serveBearer(t, "POST", fx.base+"/preview", fx.token, body, nil)
			requireStatus(t, rr, http.StatusBadRequest)
			var got APIError
			decodeJSON(t, rr, &got)
			if got.Details[tc.field] == "" || strings.Contains(rr.Body.String(), "rlex_") {
				t.Fatalf("got %s", rr.Body.String())
			}
		})
	}

	// YouTube being down does not stop a coach who knows the link.
	yt.status = 500
	p = fx.preview(t, fmt.Sprintf(`[{"exercise_id":%d,"url":"%s"}]`, fx.squat.ID, link))
	if c := p.Items[0].Check; c.Status != "unchecked" || deref(c.Reason) == "" || c.Title != nil {
		t.Fatalf("check = %+v", c)
	}
	fx.confirm(t, p.PreviewToken, http.StatusOK)
}
