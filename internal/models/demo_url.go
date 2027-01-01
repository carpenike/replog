package models

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Form-video links (ADR 033). exercises.demo_url holds one link per exercise,
// in a canonical form this file builds itself. Nothing here fetches a URL:
// a link is parsed, reduced to a video id and a start time, and rebuilt.

// MaxDemoStartSeconds is the latest start time a form-video link can carry.
const MaxDemoStartSeconds = 36000

const (
	demoYouTube = "youtube"
	demoVimeo   = "vimeo"
)

var (
	youtubeIDPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	vimeoPathPattern   = regexp.MustCompile(`^/([0-9]{1,15})/?$`)
	vimeoHashPattern   = regexp.MustCompile(`^/[0-9]{1,15}/[0-9a-f]{6,}/?$`)
	vimeoPlayerPattern = regexp.MustCompile(`^/video/([0-9]{1,15})(?:/.*)?$`)
	demoSecondsPattern = regexp.MustCompile(`^([0-9]{1,6})s?$`)
	demoClockPattern   = regexp.MustCompile(`^(?:([0-9]{1,6})h)?(?:([0-9]{1,6})m)?(?:([0-9]{1,6})s)?$`)
)

// DemoVideo is a parsed form-video link.
type DemoVideo struct {
	provider     string
	ID           string
	StartSeconds int // YouTube only
}

// IsYouTube reports whether the link is a YouTube video.
func (v DemoVideo) IsYouTube() bool { return v.provider == demoYouTube }

// URL is the canonical link stored in exercises.demo_url.
func (v DemoVideo) URL() string {
	if v.provider == demoVimeo {
		return "https://vimeo.com/" + v.ID
	}
	link := "https://www.youtube.com/watch?v=" + v.ID
	if v.StartSeconds > 0 {
		link += fmt.Sprintf("&t=%ds", v.StartSeconds)
	}
	return link
}

// ParseDemoURL reads a YouTube or Vimeo link. The host is compared whole, so
// a lookalike, a port, or user info is refused. Errors wrap ErrInvalidInput
// and never repeat the link.
func ParseDemoURL(raw string) (DemoVideo, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return DemoVideo{}, ErrNotDemoURL
	}
	// u.Host keeps any port, so "youtube.com:8443" matches nothing below.
	switch strings.ToLower(u.Host) {
	case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com",
		"youtube-nocookie.com", "www.youtube-nocookie.com":
		return youtubeVideo(u, youtubePathID(u))
	case "youtu.be", "www.youtu.be":
		id, _, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
		return youtubeVideo(u, id)
	case "vimeo.com", "www.vimeo.com":
		// An unlisted video plays only with the code after its number, which
		// the stored link and the player don't carry.
		if vimeoHashPattern.MatchString(u.Path) {
			return DemoVideo{}, fmt.Errorf("%w: is an unlisted Vimeo video, which can't be played here", ErrInvalidInput)
		}
		return vimeoVideo(vimeoPathPattern.FindStringSubmatch(u.Path))
	case "player.vimeo.com":
		return vimeoVideo(vimeoPlayerPattern.FindStringSubmatch(u.Path))
	}
	return DemoVideo{}, ErrNotDemoURL
}

// ErrNotDemoURL is a link that isn't to a video the player supports.
var ErrNotDemoURL = fmt.Errorf("%w: must be a link to a YouTube or Vimeo video", ErrInvalidInput)

func youtubePathID(u *url.URL) string {
	if u.Path == "/watch" {
		return u.Query().Get("v")
	}
	kind, rest, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	switch kind {
	case "embed", "shorts", "live", "v":
		id, _, _ := strings.Cut(rest, "/")
		return id
	}
	return ""
}

func youtubeVideo(u *url.URL, id string) (DemoVideo, error) {
	// embed/videoseries (a playlist) and embed/live_stream (a channel) are
	// player names that happen to have the shape of a video id.
	if !youtubeIDPattern.MatchString(id) || id == "videoseries" || id == "live_stream" {
		return DemoVideo{}, fmt.Errorf("%w: must be a link to one YouTube video", ErrInvalidInput)
	}
	q := u.Query()
	raw := q.Get("t")
	if raw == "" {
		raw = q.Get("start")
	}
	if raw == "" {
		if t, ok := strings.CutPrefix(u.Fragment, "t="); ok { // youtu.be/<id>#t=75s
			raw = t
		}
	}
	start, err := parseDemoStart(raw)
	if err != nil {
		return DemoVideo{}, err
	}
	return DemoVideo{provider: demoYouTube, ID: id, StartSeconds: start}, nil
}

func vimeoVideo(match []string) (DemoVideo, error) {
	if match == nil {
		return DemoVideo{}, ErrNotDemoURL
	}
	return DemoVideo{provider: demoVimeo, ID: match[1]}, nil
}

// parseDemoStart reads 75, 75s, 1m15s, or 1h2m3s. Empty is 0.
func parseDemoStart(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	total := 0
	if m := demoSecondsPattern.FindStringSubmatch(raw); m != nil {
		total = digits(m[1])
	} else if m := demoClockPattern.FindStringSubmatch(raw); m != nil {
		total = digits(m[1])*3600 + digits(m[2])*60 + digits(m[3])
	} else {
		return 0, fmt.Errorf("%w: has a start time that is not like 75s or 1m15s", ErrInvalidInput)
	}
	if total > MaxDemoStartSeconds {
		return 0, fmt.Errorf("%w: start time must be at most %d seconds", ErrInvalidInput, MaxDemoStartSeconds)
	}
	return total, nil
}

// digits converts at most six matched digits; an unmatched group is 0.
func digits(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// importDemoURL is the canonical link for an imported exercise, or "" when
// the file's value is missing or is not a form-video link. An import drops a
// bad link and keeps the exercise; ValidateImportData warns about it.
func importDemoURL(raw *string) string {
	if raw == nil {
		return ""
	}
	video, err := ParseDemoURL(*raw)
	if err != nil {
		return ""
	}
	return video.URL()
}

// YouTubeVideo is the form video for a known YouTube video id.
func YouTubeVideo(id string, start int) DemoVideo {
	return DemoVideo{provider: demoYouTube, ID: id, StartSeconds: start}
}
