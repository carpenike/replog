package api

import (
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/carpenike/replog/internal/middleware"
	"github.com/carpenike/replog/internal/models"
	"github.com/carpenike/replog/internal/youtube"
)

// Form video search (ADR 033). RepLog asks YouTube only when a coach does, and
// sends only the search text. It never ranks or picks a video: the coach may
// reorder the results in the browser.

const (
	maxFormVideoQuery    = 100
	formVideoQuerySuffix = " proper form"
	formVideoSource      = "YouTube"

	// details.reason on a search that gave no answer.
	formVideoNotConfigured = "not_configured"
	formVideoQuota         = "quota"
	formVideoRateLimit     = "rate_limit"
	formVideoUnreachable   = "unreachable"
	formVideoRefused       = "refused"
)

// FormVideo is one search result. The title and channel are a stranger's
// text: show them as plain text.
type FormVideo struct {
	VideoID         string `json:"video_id"`
	URL             string `json:"url"`
	Title           string `json:"title"`
	Channel         string `json:"channel"`
	DurationSeconds int    `json:"duration_seconds"`
	// Null when YouTube doesn't say, which is not 0.
	ViewCount *int64 `json:"view_count" extensions:"x-nullable"`
	// Upload time in UTC. Null when YouTube doesn't say.
	PublishedAt *time.Time `json:"published_at" extensions:"x-nullable"`
}

// FormVideoSearchResponse is up to ten videos, in YouTube's order.
type FormVideoSearchResponse struct {
	Query    string      `json:"query"`
	Source   string      `json:"source"` // YouTube
	Returned int         `json:"returned"`
	Videos   []FormVideo `json:"videos"`
}

// SearchFormVideos finds form videos for the web picker.
//
//	@Summary      Find form videos
//	@Description  Up to ten YouTube videos for an exercise, in YouTube's order, with view count and upload time where YouTube gives them. Coach or admin session only. Writes nothing. Titles and channels are written by strangers. 503 when search is not configured or YouTube does not answer, 429 when the day's searches are used up or this user searches too fast; details has reason and retry_at.
//	@Tags         Exercises
//	@Produce      json
//	@Param        id  path   int     true   "Exercise ID"
//	@Param        q   query  string  false  "Search text, up to 100 characters. Defaults to the exercise name plus proper form"
//	@Success      200  {object}  api.FormVideoSearchResponse
//	@Failure      400  {object}  api.APIError
//	@Failure      403  {object}  api.APIError
//	@Failure      404  {object}  api.APIError
//	@Failure      429  {object}  api.APIError
//	@Failure      503  {object}  api.APIError
//	@Router       /exercises/{id}/form-videos [get]
func (h *Handlers) SearchFormVideos(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserFromContext(r.Context())
	if user == nil || (!user.IsCoach && !user.IsAdmin) {
		WriteError(w, http.StatusForbidden, "coach or admin access required")
		return
	}
	// An on-behalf call acts as a coach but is an agent: it uses the coach
	// route, whose gate is the athlete.
	if middleware.IsServiceCredential(r.Context()) || middleware.IsOnBehalf(r.Context()) {
		WriteError(w, http.StatusForbidden, "use the athlete's coach route")
		return
	}
	h.searchFormVideos(w, r, user, r.PathValue("id"))
}

// SearchCoachFormVideos finds form videos for a coach agent.
//
//	@Summary      Find form videos as a coach
//	@Description  The search of GET /exercises/{id}/form-videos, for a caller that may write this athlete's program. The athlete only decides access and is not sent to YouTube.
//	@Tags         Coach
//	@Produce      json
//	@Param        id          path   int     true   "Athlete ID"
//	@Param        exerciseID  path   int     true   "Exercise ID"
//	@Param        q           query  string  false  "Search text, up to 100 characters. Defaults to the exercise name plus proper form"
//	@Success      200  {object}  api.FormVideoSearchResponse
//	@Failure      400  {object}  api.APIError
//	@Failure      403  {object}  api.APIError
//	@Failure      404  {object}  api.APIError
//	@Failure      429  {object}  api.APIError
//	@Failure      503  {object}  api.APIError
//	@Router       /athletes/{id}/coach/exercises/{exerciseID}/form-videos [get]
func (h *Handlers) SearchCoachFormVideos(w http.ResponseWriter, r *http.Request) {
	user, _, ok := h.coachProgramAccess(w, r, true)
	if !ok {
		return
	}
	h.searchFormVideos(w, r, user, r.PathValue("exerciseID"))
}

func (h *Handlers) searchFormVideos(w http.ResponseWriter, r *http.Request, user *models.User, rawID string) {
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id <= 0 {
		WriteError(w, http.StatusBadRequest, "invalid exercise ID")
		return
	}
	query := strings.Join(strings.Fields(r.URL.Query().Get("q")), " ")
	if !utf8.ValidString(query) || utf8.RuneCountInString(query) > maxFormVideoQuery {
		WriteValidationError(w, "q", fmt.Sprintf("must be at most %d characters", maxFormVideoQuery))
		return
	}
	exercise, err := models.GetExerciseByID(r.Context(), h.DB, id)
	if errors.Is(err, models.ErrNotFound) {
		WriteError(w, http.StatusNotFound, "exercise not found")
		return
	}
	if err != nil {
		log.Printf("api: form video search exercise %d: %v", id, err)
		WriteError(w, http.StatusInternalServerError, "failed to load the exercise")
		return
	}
	if query == "" {
		name := []rune(exercise.Name)
		query = string(name[:min(len(name), maxFormVideoQuery-len(formVideoQuerySuffix))]) + formVideoQuerySuffix
	}
	found, err := h.YouTube.Search(r.Context(), user.ID, query)
	if err != nil {
		writeFormVideoError(w, r, err)
		return
	}
	resp := FormVideoSearchResponse{Query: query, Source: formVideoSource, Returned: len(found), Videos: make([]FormVideo, 0, len(found))}
	for _, v := range found {
		resp.Videos = append(resp.Videos, FormVideo{
			VideoID: v.ID, URL: models.YouTubeVideo(v.ID, 0).URL(),
			Title: v.Title, Channel: v.Channel, DurationSeconds: v.DurationSeconds,
			ViewCount: v.Views, PublishedAt: v.PublishedAt,
		})
	}
	WriteJSON(w, http.StatusOK, resp)
}

// writeFormVideoError says why there is no answer, so that it never reads as
// an empty result.
func writeFormVideoError(w http.ResponseWriter, r *http.Request, err error) {
	status, message, details := http.StatusServiceUnavailable, "YouTube did not answer; try again in a moment", map[string]string{"reason": formVideoUnreachable}
	var limited *youtube.LimitError
	switch {
	case errors.Is(err, youtube.ErrNotConfigured):
		message, details["reason"] = "form video search is not configured", formVideoNotConfigured
	case errors.Is(err, youtube.ErrRefused):
		message, details["reason"] = "YouTube refused the search; check the server's YouTube API key", formVideoRefused
	case errors.As(err, &limited):
		until := limited.Until.In(userLocation(r)).Format(time.RFC3339)
		status = http.StatusTooManyRequests
		message, details["reason"] = "too many form video searches; try again after "+until, formVideoRateLimit
		if limited.Daily {
			message, details["reason"] = "out of form video searches until "+until, formVideoQuota
		}
		details["retry_at"] = until
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(time.Until(limited.Until).Seconds())))))
	}
	WriteJSON(w, status, APIError{Error: message, Code: status, Details: details})
}

// checkVideos looks up the links a preview would set. The result lines up
// with changes and is nil where a change clears the video. problem names what
// is wrong with the item field at. When YouTube can't be asked, every check is
// unchecked and the preview still stands.
func (h *Handlers) checkVideos(r *http.Request, items []CoachExerciseVideoItem, changes []models.ExerciseVideoChange) (checks []*CoachExerciseVideoCheck, at, problem string) {
	checks = make([]*CoachExerciseVideoCheck, len(changes))
	ids := make([]string, 0, len(changes))
	for _, c := range changes {
		if c.Video != nil {
			ids = append(ids, c.Video.ID)
		}
	}
	if len(ids) == 0 {
		return checks, "", ""
	}
	found, err := h.YouTube.Lookup(r.Context(), ids)
	for i, c := range changes {
		if c.Video == nil {
			continue
		}
		if err != nil {
			reason := "YouTube did not answer"
			var limited *youtube.LimitError
			if errors.Is(err, youtube.ErrNotConfigured) {
				reason = "form video search is not configured"
			} else if errors.Is(err, youtube.ErrRefused) {
				reason = "YouTube refused the lookup; check the server's YouTube API key"
			} else if errors.As(err, &limited) {
				reason = "YouTube is refusing lookups for now"
			}
			checks[i] = &CoachExerciseVideoCheck{Status: videoCheckUnchecked, Reason: &reason}
			continue
		}
		field := fmt.Sprintf("items[%d].", i)
		v, ok := found[c.Video.ID]
		if !ok {
			return nil, field + "url", "is not a video on YouTube, or it is private"
		}
		if v.Problem != "" {
			return nil, field + "url", v.Problem
		}
		if v.DurationSeconds > 0 && c.Video.StartSeconds >= v.DurationSeconds {
			if items[i].StartSeconds != nil {
				field += "start_seconds"
			} else {
				field += "url"
			}
			return nil, field, fmt.Sprintf("starts at %d seconds, but the video is %d seconds long", c.Video.StartSeconds, v.DurationSeconds)
		}
		checks[i] = &CoachExerciseVideoCheck{Status: videoCheckVerified, Title: &v.Title, Channel: &v.Channel, DurationSeconds: &v.DurationSeconds}
	}
	return checks, "", ""
}
