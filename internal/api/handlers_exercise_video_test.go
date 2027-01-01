package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/carpenike/replog/internal/models"
)

const (
	videoA = "https://www.youtube.com/watch?v=AAAAAAAAAA1"
	videoB = "https://www.youtube.com/watch?v=BBBBBBBBBB2"
)

// wholeExercise is every column of the row except demo_url and updated_at.
func wholeExercise(t *testing.T, env *testEnv, id int64) string {
	t.Helper()
	cols := []string{}
	rows, err := env.DB.Query(`SELECT name FROM pragma_table_info('exercises') ORDER BY cid`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			t.Fatal(err)
		}
		if col != "demo_url" && col != "updated_at" {
			cols = append(cols, "quote("+col+")")
		}
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if len(cols) < 6 {
		t.Fatalf("exercise columns = %v", cols)
	}
	var out string
	if err := env.DB.QueryRow(`SELECT `+strings.Join(cols, `||'|'||`)+` FROM exercises WHERE id = ?`, id).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func demoURL(t *testing.T, env *testEnv, id int64) string {
	t.Helper()
	var link string
	if err := env.DB.QueryRow(`SELECT COALESCE(demo_url, '') FROM exercises WHERE id = ?`, id).Scan(&link); err != nil {
		t.Fatal(err)
	}
	return link
}

func setDemoURL(t *testing.T, env *testEnv, id int64, link string) {
	t.Helper()
	if _, err := env.DB.Exec(`UPDATE exercises SET demo_url = ? WHERE id = ?`, link, id); err != nil {
		t.Fatal(err)
	}
}

func confirmVideoBody(token string) string {
	return `{"preview_token":"` + token + `","confirm":true}`
}

type formVideoFixture struct {
	env     *testEnv
	coach   *models.User
	athlete *models.Athlete
	token   string
	base    string
	squat   *models.Exercise
	press   *models.Exercise
}

func newFormVideoFixture(t *testing.T) formVideoFixture {
	t.Helper()
	env := setupTest(t)
	coach := env.createUser(t, "coach", true, false)
	athlete := env.createAthlete(t, "Athlete One", coach.ID)
	fx := formVideoFixture{
		env: env, coach: coach, athlete: athlete, token: env.coachServiceToken(t, coach.ID),
		base:  fmt.Sprintf("/api/athletes/%d/coach/exercise-videos", athlete.ID),
		squat: env.createExercise(t, "Back Squat"), press: env.createExercise(t, "Overhead Press"),
	}
	if _, err := env.DB.Exec(`UPDATE exercises SET tier = 'foundational', form_notes = 'Brace.', rest_seconds = 150, featured = 1, unilateral = 1`); err != nil {
		t.Fatal(err)
	}
	return fx
}

func (fx formVideoFixture) preview(t *testing.T, items string) CoachExerciseVideoPreviewResponse {
	t.Helper()
	rr := fx.env.serveBearer(t, "POST", fx.base+"/preview", fx.token, `{"items":`+items+`}`, nil)
	requireStatus(t, rr, http.StatusOK)
	var out CoachExerciseVideoPreviewResponse
	decodeJSON(t, rr, &out)
	return out
}

func (fx formVideoFixture) confirm(t *testing.T, token string, want int) CoachExerciseVideoConfirmResponse {
	t.Helper()
	rr := fx.env.serveBearer(t, "POST", fx.base+"/confirm", fx.token, confirmVideoBody(token), nil)
	requireStatus(t, rr, want)
	var out CoachExerciseVideoConfirmResponse
	if want == http.StatusOK {
		decodeJSON(t, rr, &out)
	}
	return out
}

func TestCoachExerciseVideos_PreviewThenConfirm(t *testing.T) {
	fx := newFormVideoFixture(t)
	setDemoURL(t, fx.env, fx.press.ID, videoA)
	squatRow, pressRow := wholeExercise(t, fx.env, fx.squat.ID), wholeExercise(t, fx.env, fx.press.ID)

	p := fx.preview(t, fmt.Sprintf(`[{"exercise_id":%d,"url":"https://youtu.be/AAAAAAAAAA1?t=1m15s"},{"exercise_id":%d,"url":"%s","start_seconds":5}]`, fx.squat.ID, fx.press.ID, videoB+"&t=99s"))
	if p.AppliesTo != "all_athletes" || !strings.HasPrefix(p.PreviewToken, "rlex_") || p.ExpiresAt == "" || len(p.Items) != 2 {
		t.Fatalf("preview = %+v", p)
	}
	first, second := p.Items[0], p.Items[1]
	if first.ExerciseName != "Back Squat" || first.Action != "set" || first.CurrentURL != nil || deref(first.NewURL) != videoA+"&t=75s" || first.StartSeconds != 75 || first.Check == nil || first.Check.Status != "unchecked" {
		t.Fatalf("first = %+v", first)
	}
	if second.Action != "replace" || deref(second.CurrentURL) != videoA || deref(second.NewURL) != videoB+"&t=5s" || second.StartSeconds != 5 {
		t.Fatalf("second = %+v", second)
	}
	if demoURL(t, fx.env, fx.squat.ID) != "" || demoURL(t, fx.env, fx.press.ID) != videoA {
		t.Fatal("preview wrote")
	}

	requireStatus(t, fx.env.serveBearer(t, "POST", fx.base+"/confirm", fx.token, `{"preview_token":"`+p.PreviewToken+`"}`, nil), http.StatusBadRequest)
	done := fx.confirm(t, p.PreviewToken, http.StatusOK)
	if done.AppliesTo != "all_athletes" || len(done.Exercises) != 2 || deref(done.Exercises[0].DemoURL) != videoA+"&t=75s" || deref(done.Exercises[1].DemoURL) != videoB+"&t=5s" {
		t.Fatalf("confirmed = %+v", done)
	}
	if got := wholeExercise(t, fx.env, fx.squat.ID); got != squatRow {
		t.Fatalf("squat row changed: %s -> %s", squatRow, got)
	}
	if got := wholeExercise(t, fx.env, fx.press.ID); got != pressRow {
		t.Fatalf("press row changed: %s -> %s", pressRow, got)
	}
	fx.confirm(t, p.PreviewToken, http.StatusBadRequest) // one use

	// The list carries the link, and null when there is none.
	fx.env.createExercise(t, "Plank")
	rr := fx.env.serveBearer(t, "GET", fmt.Sprintf("/api/athletes/%d/coach/exercises", fx.athlete.ID), fx.token, nil, nil)
	requireStatus(t, rr, http.StatusOK)
	if body := rr.Body.String(); strings.Count(body, `"demo_url"`) != 3 || strings.Count(body, `"demo_url":null`) != 1 {
		t.Fatalf("list = %s", body)
	}

	// Unchanged, then clear.
	p = fx.preview(t, fmt.Sprintf(`[{"exercise_id":%d,"url":"%s","start_seconds":75},{"exercise_id":%d,"url":null}]`, fx.squat.ID, videoA, fx.press.ID))
	if p.Items[0].Action != "unchanged" || p.Items[1].Action != "clear" || p.Items[1].NewURL != nil || p.Items[1].Check != nil {
		t.Fatalf("preview = %+v", p.Items)
	}
	fx.confirm(t, p.PreviewToken, http.StatusOK)
	if demoURL(t, fx.env, fx.squat.ID) != videoA+"&t=75s" || demoURL(t, fx.env, fx.press.ID) != "" {
		t.Fatal("clear or unchanged stored the wrong link")
	}
}

func TestCoachExerciseVideos_BadItemFailsTheWholePreview(t *testing.T) {
	fx := newFormVideoFixture(t)
	good := fmt.Sprintf(`{"exercise_id":%d,"url":"%s"}`, fx.squat.ID, videoA)
	link := func(url string) string { return fmt.Sprintf(`{"exercise_id":%d,"url":%q}`, fx.press.ID, url) }
	for name, tc := range map[string]struct{ item, field string }{
		"lookalike":        {link("https://youtube.com.evil.com/watch?v=AAAAAAAAAA1"), "items[1].url"},
		"user info":        {link("https://user@youtube.com/watch?v=AAAAAAAAAA1"), "items[1].url"},
		"script":           {link("javascript:alert(1)"), "items[1].url"},
		"vimeo":            {link("https://vimeo.com/76979871"), "items[1].url"},
		"empty":            {link(""), "items[1].url"},
		"missing url":      {fmt.Sprintf(`{"exercise_id":%d}`, fx.press.ID), "items[1].url"},
		"wrong type":       {fmt.Sprintf(`{"exercise_id":%d,"url":5}`, fx.press.ID), "items[1]"},
		"not an object":    {`null`, "items[1]"},
		"unknown key":      {fmt.Sprintf(`{"exercise_id":%d,"url":null,"tier":"x"}`, fx.press.ID), "items[1].tier"},
		"late start":       {fmt.Sprintf(`{"exercise_id":%d,"url":"%s","start_seconds":36001}`, fx.press.ID, videoB), "items[1].start_seconds"},
		"negative start":   {fmt.Sprintf(`{"exercise_id":%d,"url":"%s","start_seconds":-1}`, fx.press.ID, videoB), "items[1].start_seconds"},
		"start on a clear": {fmt.Sprintf(`{"exercise_id":%d,"url":null,"start_seconds":5}`, fx.press.ID), "items[1].start_seconds"},
		"duplicate":        {good, "items[1].exercise_id"},
		"no such exercise": {`{"exercise_id":99999,"url":null}`, "items[1].exercise_id"},
		"no id":            {`{"url":null}`, "items[1].exercise_id"},
	} {
		t.Run(name, func(t *testing.T) {
			rr := fx.env.serveBearer(t, "POST", fx.base+"/preview", fx.token, `{"items":[`+good+`,`+tc.item+`]}`, nil)
			requireStatus(t, rr, http.StatusBadRequest)
			var got APIError
			decodeJSON(t, rr, &got)
			if got.Details[tc.field] == "" || strings.Contains(rr.Body.String(), "rlex_") {
				t.Fatalf("want %s named and no token: %s", tc.field, rr.Body.String())
			}
			if strings.Contains(rr.Body.String(), "or Vimeo") {
				t.Fatalf("offers Vimeo, which this route refuses: %s", rr.Body.String())
			}
		})
	}
	many := strings.TrimSuffix(strings.Repeat(good+",", 21), ",")
	for _, body := range []string{`{}`, `{"items":[]}`, `{"items":[` + many + `]}`, `{"items":[` + good + `],"extra":1}`, `[]`} {
		requireStatus(t, fx.env.serveBearer(t, "POST", fx.base+"/preview", fx.token, body, nil), http.StatusBadRequest)
	}
	if demoURL(t, fx.env, fx.squat.ID) != "" {
		t.Fatal("a refused preview wrote")
	}
}

func TestCoachExerciseVideos_DriftWritesNothing(t *testing.T) {
	fx := newFormVideoFixture(t)
	both := fmt.Sprintf(`[{"exercise_id":%d,"url":"%s"},{"exercise_id":%d,"url":"%s"}]`, fx.squat.ID, videoA, fx.press.ID, videoA)
	p := fx.preview(t, both)
	setDemoURL(t, fx.env, fx.press.ID, videoB)
	fx.confirm(t, p.PreviewToken, http.StatusConflict)
	if demoURL(t, fx.env, fx.squat.ID) != "" || demoURL(t, fx.env, fx.press.ID) != videoB {
		t.Fatal("a stale confirm wrote")
	}

	// An unchanged item is checked too.
	p = fx.preview(t, fmt.Sprintf(`[{"exercise_id":%d,"url":"%s"},{"exercise_id":%d,"url":"%s"}]`, fx.squat.ID, videoA, fx.press.ID, videoB))
	if p.Items[1].Action != "unchanged" {
		t.Fatalf("items = %+v", p.Items)
	}
	setDemoURL(t, fx.env, fx.press.ID, videoA)
	fx.confirm(t, p.PreviewToken, http.StatusConflict)
	if demoURL(t, fx.env, fx.squat.ID) != "" {
		t.Fatal("a stale confirm wrote")
	}
}

func TestCoachExerciseVideos_TokenIsBoundAndExpires(t *testing.T) {
	fx := newFormVideoFixture(t)
	item := fmt.Sprintf(`[{"exercise_id":%d,"url":"%s"}]`, fx.squat.ID, videoA)
	p := fx.preview(t, item)

	// An admin may write for this athlete but did not mint the token.
	admin := fx.env.createUser(t, "admin", true, true)
	requireStatus(t, fx.env.do(t, "POST", fx.base+"/confirm", confirmVideoBody(p.PreviewToken), fx.env.loginAs(t, admin)), http.StatusBadRequest)
	// Another athlete of the same coach, and the alias and rename routes.
	second := fx.env.createAthlete(t, "Athlete Two", fx.coach.ID)
	requireStatus(t, fx.env.serveBearer(t, "POST", fmt.Sprintf("/api/athletes/%d/coach/exercise-videos/confirm", second.ID), fx.token, confirmVideoBody(p.PreviewToken), nil), http.StatusBadRequest)
	for _, route := range []string{"aliases", "rename"} {
		path := fmt.Sprintf("/api/athletes/%d/coach/exercises/%d/%s/confirm", fx.athlete.ID, fx.squat.ID, route)
		requireStatus(t, fx.env.serveBearer(t, "POST", path, fx.token, confirmVideoBody(p.PreviewToken), nil), http.StatusBadRequest)
	}
	if demoURL(t, fx.env, fx.squat.ID) != "" {
		t.Fatal("a misused token wrote")
	}
	fx.confirm(t, p.PreviewToken, http.StatusOK) // none of those spent it

	p = fx.preview(t, fmt.Sprintf(`[{"exercise_id":%d,"url":null}]`, fx.squat.ID))
	store := fx.env.Handlers.exerciseGrants()
	store.mu.Lock()
	for k, g := range store.byHash {
		if strings.Contains(k, p.PreviewToken) {
			t.Error("the token is stored in the clear")
		}
		g.expires = time.Now().Add(-time.Second)
		store.byHash[k] = g
	}
	store.mu.Unlock()
	fx.confirm(t, p.PreviewToken, http.StatusBadRequest)
	if demoURL(t, fx.env, fx.squat.ID) != videoA {
		t.Fatal("an expired token wrote")
	}
}

// Alias and rename tokens share an exercise, so only the kind tells them apart.
func TestExerciseGrants_KindsDoNotMix(t *testing.T) {
	fx := newFormVideoFixture(t)
	base := fmt.Sprintf("/api/athletes/%d/coach/exercises/%d/", fx.athlete.ID, fx.squat.ID)
	for route, body := range map[string]string{"aliases": `{"alias":"Squat"}`, "rename": `{"name":"Squat"}`} {
		rr := fx.env.serveBearer(t, "POST", base+route+"/preview", fx.token, body, nil)
		requireStatus(t, rr, http.StatusOK)
		var got struct {
			PreviewToken string `json:"preview_token"`
		}
		decodeJSON(t, rr, &got)
		other := map[string]string{"aliases": "rename", "rename": "aliases"}[route]
		requireStatus(t, fx.env.serveBearer(t, "POST", base+other+"/confirm", fx.token, confirmVideoBody(got.PreviewToken), nil), http.StatusBadRequest)
		fx.confirm(t, got.PreviewToken, http.StatusBadRequest)
	}
}

func TestCoachExerciseVideos_Access(t *testing.T) {
	fx := newFormVideoFixture(t)
	env := fx.env
	kid := env.createUser(t, "kid", false, false)
	if _, err := env.DB.Exec(`UPDATE users SET athlete_id = ? WHERE id = ?`, fx.athlete.ID, kid.ID); err != nil {
		t.Fatal(err)
	}
	other := env.createUser(t, "other", true, false)
	kidCookies, otherCookies := env.loginAs(t, kid), env.loginAs(t, other)
	otherToken := env.coachServiceToken(t, other.ID)
	for path, body := range map[string]string{
		"/preview": fmt.Sprintf(`{"items":[{"exercise_id":%d,"url":null}]}`, fx.squat.ID),
		"/confirm": confirmVideoBody("rlex_x"),
	} {
		requireStatus(t, env.do(t, "POST", fx.base+path, body, nil), http.StatusUnauthorized)
		requireStatus(t, env.do(t, "POST", fx.base+path, body, kidCookies), http.StatusForbidden)
		requireStatus(t, env.do(t, "POST", fx.base+path, body, otherCookies), http.StatusForbidden)
		requireStatus(t, env.serveBearer(t, "POST", fx.base+path, otherToken, body, nil), http.StatusForbidden)
	}
}

func TestExerciseCRUD_DemoURLMustParse(t *testing.T) {
	env := setupTest(t)
	coach := env.createUser(t, "coach", true, false)
	cookies := env.loginAs(t, coach)
	badField := func(method, path, link string) {
		t.Helper()
		rr := env.do(t, method, path, fmt.Sprintf(`{"name":"Row","form_notes":"new","demo_url":%q}`, link), cookies)
		requireStatus(t, rr, http.StatusBadRequest)
		var got APIError
		decodeJSON(t, rr, &got)
		if got.Details["demo_url"] == "" {
			t.Fatalf("demo_url not named: %s", rr.Body.String())
		}
	}
	badField("POST", "/api/exercises", "javascript:alert(1)")

	rr := env.do(t, "POST", "/api/exercises", `{"name":"Row","demo_url":"https://youtu.be/AAAAAAAAAA1?t=75"}`, cookies)
	requireStatus(t, rr, http.StatusCreated)
	var ex Exercise
	decodeJSON(t, rr, &ex)
	if deref(ex.DemoURL) != videoA+"&t=75s" {
		t.Fatalf("created = %+v", ex)
	}
	path := fmt.Sprintf("/api/exercises/%d", ex.ID)
	badField("PUT", path, "https://example.com/row.mp4")

	// An old link that no longer parses does not block editing the cues.
	setDemoURL(t, env, ex.ID, "https://example.com/old.mp4")
	requireStatus(t, env.do(t, "PUT", path, `{"name":"Row","form_notes":"Elbows in.","demo_url":"https://example.com/old.mp4"}`, cookies), http.StatusOK)
	if got := demoURL(t, env, ex.ID); got != "https://example.com/old.mp4" {
		t.Fatalf("unchanged link became %q", got)
	}
	requireStatus(t, env.do(t, "PUT", path, `{"name":"Row","demo_url":"https://vimeo.com/76979871"}`, cookies), http.StatusOK)
	if got := demoURL(t, env, ex.ID); got != "https://vimeo.com/76979871" {
		t.Fatalf("vimeo = %q", got)
	}
	requireStatus(t, env.do(t, "PUT", path, `{"name":"Row"}`, cookies), http.StatusOK)
	if got := demoURL(t, env, ex.ID); got != "" {
		t.Fatalf("cleared link = %q", got)
	}
	requireStatus(t, env.do(t, "PUT", "/api/exercises/99999", `{"name":"Row"}`, cookies), http.StatusNotFound)
}
