package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/carpenike/replog/internal/models"
)

// Coach form videos (ADR 033). An exercise has one video link and every
// athlete who does that exercise sees it, so a change is a preview that
// writes nothing and returns a one-time token, then a confirm that applies
// exactly what was previewed. Only exercises.demo_url is written.

const (
	maxExerciseVideoItems = 20
	videoAppliesTo        = "all_athletes"
	videoCheckUnchecked   = "unchecked"
	videoCheckVerified    = "verified"
)

// CoachExerciseVideoItem is one link to set. A null url clears the video.
type CoachExerciseVideoItem struct {
	ExerciseID   int64   `json:"exercise_id"`
	URL          *string `json:"url"`
	StartSeconds *int    `json:"start_seconds,omitempty"`
}

// CoachExerciseVideoPreviewRequest is the set of links to check.
type CoachExerciseVideoPreviewRequest struct {
	Items []CoachExerciseVideoItem `json:"items"`
}

// CoachExerciseVideoCheck says whether the video is known to exist. The title
// and channel are a stranger's text: show them as plain text.
type CoachExerciseVideoCheck struct {
	Status          string  `json:"status"`                     // verified, or unchecked: nobody has confirmed the video exists
	Reason          *string `json:"reason,omitempty"`           // why it is unchecked
	Title           *string `json:"title,omitempty"`            // verified only
	Channel         *string `json:"channel,omitempty"`          // verified only
	DurationSeconds *int    `json:"duration_seconds,omitempty"` // verified only
}

// CoachExerciseVideoChange is one checked change.
type CoachExerciseVideoChange struct {
	ExerciseID   int64                    `json:"exercise_id"`
	ExerciseName string                   `json:"exercise_name"`
	CurrentURL   *string                  `json:"current_url"`
	NewURL       *string                  `json:"new_url"`
	StartSeconds int                      `json:"start_seconds"`
	Action       string                   `json:"action"` // set, replace, clear, or unchanged
	Check        *CoachExerciseVideoCheck `json:"check"`  // null when the change clears the video
}

// CoachExerciseVideoPreviewResponse is the checked change. Nothing is written.
type CoachExerciseVideoPreviewResponse struct {
	AppliesTo    string                     `json:"applies_to"` // all_athletes
	Items        []CoachExerciseVideoChange `json:"items"`
	PreviewToken string                     `json:"preview_token"`
	ExpiresAt    string                     `json:"expires_at"`
}

// CoachExerciseVideoConfirmResponse is every exercise in the change, as stored.
type CoachExerciseVideoConfirmResponse struct {
	AppliesTo string                  `json:"applies_to"` // all_athletes
	Exercises []CoachExerciseResponse `json:"exercises"`
}

// PreviewCoachExerciseVideos checks form-video links. It writes nothing.
//
//	@Summary      Preview exercise form videos
//	@Description  Checks 1 to 20 YouTube links, one per exercise. url null clears the video. start_seconds overrides a start time in the link. An exercise is shared, so the change applies to every athlete who does it. Does not write. One bad item fails the whole preview and names its index. When form video search is configured, each video is looked up: one that is missing, private, age-restricted or not embeddable, or a start past its end, is a bad item, and check has the title, channel and length. Otherwise check is unchecked with a reason. The token lasts 15 minutes and works once.
//	@Tags         Coach
//	@Accept       json
//	@Produce      json
//	@Param        id    path  int                                   true  "Athlete ID"
//	@Param        body  body  api.CoachExerciseVideoPreviewRequest  true  "Links"
//	@Success      200  {object}  api.CoachExerciseVideoPreviewResponse
//	@Failure      400  {object}  api.APIError
//	@Failure      403  {object}  api.APIError
//	@Failure      404  {object}  api.APIError
//	@Router       /athletes/{id}/coach/exercise-videos/preview [post]
func (h *Handlers) PreviewCoachExerciseVideos(w http.ResponseWriter, r *http.Request) {
	user, athlete, ok := h.coachProgramAccess(w, r, true)
	if !ok {
		return
	}
	items, ok := decodeVideoItems(w, r)
	if !ok {
		return
	}
	changes := make([]models.ExerciseVideoChange, 0, len(items))
	seen := map[int64]bool{}
	for i, item := range items {
		at := fmt.Sprintf("items[%d]", i)
		if item.ExerciseID <= 0 {
			WriteValidationError(w, at+".exercise_id", "must be a positive integer")
			return
		}
		if seen[item.ExerciseID] {
			WriteValidationError(w, at+".exercise_id", "is in the list twice")
			return
		}
		seen[item.ExerciseID] = true
		video, field, err := item.video()
		if err != nil {
			WriteValidationError(w, at+"."+field, inputMessage(err))
			return
		}
		change, err := models.PlanExerciseVideo(r.Context(), h.DB, item.ExerciseID, video)
		if errors.Is(err, models.ErrNotFound) {
			WriteValidationError(w, at+".exercise_id", "exercise not found")
			return
		}
		if err != nil {
			log.Printf("api: preview exercise videos: %v", err)
			WriteError(w, http.StatusInternalServerError, "failed to preview the videos")
			return
		}
		changes = append(changes, *change)
	}
	checks, at, problem := h.checkVideos(r, items, changes)
	if problem != "" {
		WriteValidationError(w, at, problem)
		return
	}
	token, expires, err := h.issueExerciseGrant(exerciseGrant{userID: user.ID, athleteID: athlete.ID, videos: changes}, time.Now())
	if err != nil {
		log.Printf("api: preview exercise videos token: %v", err)
		WriteError(w, http.StatusInternalServerError, "failed to preview the videos")
		return
	}
	resp := CoachExerciseVideoPreviewResponse{
		AppliesTo: videoAppliesTo, Items: make([]CoachExerciseVideoChange, 0, len(changes)),
		PreviewToken: token, ExpiresAt: expires.In(userLocation(r)).Format(time.RFC3339),
	}
	for i, c := range changes {
		row := CoachExerciseVideoChange{
			ExerciseID: c.ExerciseID, ExerciseName: c.ExerciseName,
			CurrentURL: c.CurrentURL(), NewURL: c.NewURL(), Action: c.Action, Check: checks[i],
		}
		if c.Video != nil {
			row.StartSeconds = c.Video.StartSeconds
		}
		resp.Items = append(resp.Items, row)
	}
	WriteJSON(w, http.StatusOK, resp)
}

// ConfirmCoachExerciseVideos applies previewed form-video links.
//
//	@Summary      Set exercise form videos
//	@Description  confirm must be true. Applies every previewed link in one transaction, or none. Changes only the exercise's video link, for every athlete who does it. 409 when a link changed after the preview.
//	@Tags         Coach
//	@Accept       json
//	@Produce      json
//	@Param        id    path  int                              true  "Athlete ID"
//	@Param        body  body  api.CoachExerciseConfirmRequest  true  "Preview token"
//	@Success      200  {object}  api.CoachExerciseVideoConfirmResponse
//	@Failure      400  {object}  api.APIError
//	@Failure      403  {object}  api.APIError
//	@Failure      404  {object}  api.APIError
//	@Failure      409  {object}  api.APIError
//	@Router       /athletes/{id}/coach/exercise-videos/confirm [post]
func (h *Handlers) ConfirmCoachExerciseVideos(w http.ResponseWriter, r *http.Request) {
	user, athlete, ok := h.coachProgramAccess(w, r, true)
	if !ok {
		return
	}
	req, ok := decodeExerciseConfirm(w, r)
	if !ok {
		return
	}
	grant, ok := h.consumeExerciseGrant(user.ID, athlete.ID, 0, exerciseGrantVideos, req.PreviewToken, time.Now())
	if !ok {
		WriteValidationError(w, "preview_token", "is invalid or expired")
		return
	}
	rows, err := models.ApplyExerciseVideos(r.Context(), h.DB, grant.videos)
	if errors.Is(err, models.ErrExerciseChanged) {
		WriteError(w, http.StatusConflict, "a video link changed since the preview; preview again")
		return
	}
	if err != nil {
		log.Printf("api: set exercise videos: %v", err)
		WriteError(w, http.StatusInternalServerError, "failed to set the videos")
		return
	}
	ids := make([]int64, 0, len(rows))
	resp := CoachExerciseVideoConfirmResponse{AppliesTo: videoAppliesTo, Exercises: make([]CoachExerciseResponse, 0, len(rows))}
	for _, row := range rows {
		ids = append(ids, row.ID)
		resp.Exercises = append(resp.Exercises, coachExerciseResponse(row, false))
	}
	log.Printf("api: coach exercise videos %v changed by user %d", ids, user.ID)
	WriteJSON(w, http.StatusOK, resp)
}

// decodeVideoItems reads the preview body strictly: unknown keys are refused,
// and url must be present, so a forgotten link cannot read as a clear.
func decodeVideoItems(w http.ResponseWriter, r *http.Request) ([]CoachExerciseVideoItem, bool) {
	var body struct {
		Items []json.RawMessage `json:"items"`
	}
	if !decodeStrict(w, r, map[string]struct{}{"items": {}}, "preview accepts items", &body) {
		return nil, false
	}
	if len(body.Items) == 0 || len(body.Items) > maxExerciseVideoItems {
		WriteValidationError(w, "items", fmt.Sprintf("must have 1 to %d items", maxExerciseVideoItems))
		return nil, false
	}
	allowed := map[string]struct{}{"exercise_id": {}, "url": {}, "start_seconds": {}}
	items := make([]CoachExerciseVideoItem, 0, len(body.Items))
	for i, raw := range body.Items {
		at := fmt.Sprintf("items[%d]", i)
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(raw, &keys); err != nil || keys == nil {
			WriteValidationError(w, at, "must be an object")
			return nil, false
		}
		if extra := unknownKeys(raw, allowed, at); len(extra) > 0 {
			WriteValidationError(w, extra[0], "an item accepts exercise_id, url, and start_seconds")
			return nil, false
		}
		if _, ok := keys["url"]; !ok {
			WriteValidationError(w, at+".url", "is required; send null to clear the video")
			return nil, false
		}
		var item CoachExerciseVideoItem
		if err := json.Unmarshal(raw, &item); err != nil {
			WriteValidationError(w, at, "has a value of the wrong type")
			return nil, false
		}
		items = append(items, item)
	}
	return items, true
}

// video parses the item's link, or returns nil when it clears the video. On
// an error it names the field at fault.
func (item CoachExerciseVideoItem) video() (*models.DemoVideo, string, error) {
	if start := item.StartSeconds; start != nil {
		if item.URL == nil {
			return nil, "start_seconds", errors.New("cannot be set when url is null")
		}
		if *start < 0 || *start > models.MaxDemoStartSeconds {
			return nil, "start_seconds", fmt.Errorf("must be 0 to %d", models.MaxDemoStartSeconds)
		}
	}
	if item.URL == nil {
		return nil, "", nil
	}
	video, err := models.ParseDemoURL(*item.URL)
	if err != nil && !errors.Is(err, models.ErrNotDemoURL) {
		return nil, "url", err
	}
	// Coach agents set YouTube links only, so this doesn't offer Vimeo.
	if err != nil || !video.IsYouTube() {
		return nil, "url", errors.New("must be a YouTube link")
	}
	if item.StartSeconds != nil {
		video.StartSeconds = *item.StartSeconds
	}
	return &video, "", nil
}

// decodeExerciseConfirm reads a preview token that the caller confirmed.
func decodeExerciseConfirm(w http.ResponseWriter, r *http.Request) (CoachExerciseConfirmRequest, bool) {
	var req CoachExerciseConfirmRequest
	if !decodeStrict(w, r, map[string]struct{}{"preview_token": {}, "confirm": {}}, "confirm accepts preview_token and confirm", &req) {
		return req, false
	}
	if strings.TrimSpace(req.PreviewToken) == "" {
		WriteValidationError(w, "preview_token", "is required")
		return req, false
	}
	if !req.Confirm {
		WriteValidationError(w, "confirm", "must be true")
		return req, false
	}
	return req, true
}
