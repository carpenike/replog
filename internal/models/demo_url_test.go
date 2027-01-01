package models

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/carpenike/replog/internal/importers"
)

func TestParseDemoURL_Accepts(t *testing.T) {
	const id = "AAAAAAAAAA1"
	const plain = "https://www.youtube.com/watch?v=" + id
	for raw, want := range map[string]string{
		"https://www.youtube.com/watch?v=" + id:                       plain,
		"http://youtube.com/watch?v=" + id:                            plain,
		"https://m.youtube.com/watch?v=" + id:                         plain,
		"https://music.youtube.com/watch?v=" + id:                     plain,
		"HTTPS://WWW.YouTube.com/watch?v=" + id:                       plain,
		"https://www.youtube.com/shorts/" + id:                        plain,
		"https://www.youtube.com/embed/" + id + "?rel=0":              plain,
		"https://www.youtube.com/live/" + id + "?si=x":                plain,
		"https://www.youtube.com/v/" + id:                             plain,
		"https://www.youtube-nocookie.com/embed/" + id + "?start=9":   plain + "&t=9s",
		"https://youtube-nocookie.com/embed/" + id:                    plain,
		"https://youtu.be/" + id:                                      plain,
		"  https://youtu.be/" + id + "?si=track  ":                    plain,
		"https://www.youtube.com/watch?list=PL1&v=" + id + "&index=2": plain,
		// Start times.
		"https://youtu.be/" + id + "?t=75":                 plain + "&t=75s",
		"https://youtu.be/" + id + "?t=75s":                plain + "&t=75s",
		"https://youtu.be/" + id + "?t=1m15s":              plain + "&t=75s",
		"https://youtu.be/" + id + "?t=1h2m3s":             plain + "&t=3723s",
		"https://youtu.be/" + id + "?t=2m":                 plain + "&t=120s",
		"https://youtu.be/" + id + "?start=75":             plain + "&t=75s",
		"https://youtu.be/" + id + "?t=0":                  plain,
		"https://youtu.be/" + id + "?t=":                   plain,
		"https://youtu.be/" + id + "?t=36000":              plain + "&t=36000s",
		"https://youtu.be/" + id + "?t=10h":                plain + "&t=36000s",
		"https://youtu.be/" + id + "#t=1m15s":              plain + "&t=75s",
		"https://youtu.be/" + id + "#top":                  plain,
		"https://vimeo.com/76979871":                       "https://vimeo.com/76979871",
		"https://player.vimeo.com/video/76979871?h=abcdef": "https://vimeo.com/76979871",
	} {
		got, err := ParseDemoURL(raw)
		if err != nil {
			t.Errorf("%q refused: %v", raw, err)
			continue
		}
		if got.URL() != want {
			t.Errorf("%q = %q, want %q", raw, got.URL(), want)
		}
		again, err := ParseDemoURL(got.URL())
		if err != nil || again != got {
			t.Errorf("%q does not round-trip: %+v, %v", got.URL(), again, err)
		}
	}
}

func TestParseDemoURL_Refuses(t *testing.T) {
	const id = "AAAAAAAAAA1"
	for _, raw := range []string{
		"",
		"not a url",
		"www.youtube.com/watch?v=" + id,
		"//www.youtube.com/watch?v=" + id,
		"javascript:alert(1)",
		"javascript://www.youtube.com/watch?v=" + id,
		"data:text/html,<script>1</script>",
		"ftp://youtube.com/watch?v=" + id,
		"https://youtube.com.evil.com/watch?v=" + id,
		"https://evil.com/youtube.com/watch?v=" + id,
		"https://notyoutube.com/watch?v=" + id,
		"https://evil.youtube.com/watch?v=" + id,
		"https://youtube.com./watch?v=" + id,
		"https://user@youtube.com/watch?v=" + id,
		"https://youtube.com@evil.com/watch?v=" + id,
		"https://user:pass@youtu.be/" + id,
		"https://youtube.com:443/watch?v=" + id,
		"https://youtube.com:/watch?v=" + id,
		"https://youtu.be:8443/" + id,
		"https://www.youtube.com/watch?v=short",
		"https://www.youtube.com/watch?v=" + id + "2",
		"https://www.youtube.com/watch?v=AAAAAAAAA%261",
		"https://www.youtube.com/watch",
		"https://www.youtube.com/playlist?list=PL1",
		"https://www.youtube.com/@channel",
		"https://www.youtube.com/embed/videoseries?list=PL1",
		"https://www.youtube.com/embed/live_stream?channel=UC1",
		"https://vimeo.com/76979871/abcdef1234",
		"https://youtu.be/",
		"https://youtu.be/" + id + "?t=36001",
		"https://youtu.be/" + id + "?t=10h1s",
		"https://youtu.be/" + id + "?t=-5",
		"https://youtu.be/" + id + "?t=99999999999999999999",
		"https://youtu.be/" + id + "?t=1m15",
		"https://youtu.be/" + id + "?start=soon",
		"https://vimeo.com/channels/staff",
		"https://vimeo.com.evil.com/76979871",
		"https://example.com/squat.mp4",
	} {
		got, err := ParseDemoURL(raw)
		if err == nil {
			t.Errorf("%q accepted as %q", raw, got.URL())
			continue
		}
		if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%q: %v does not wrap ErrInvalidInput", raw, err)
		}
		if raw != "" && strings.Contains(err.Error(), raw) {
			t.Errorf("%q: error repeats the link: %v", raw, err)
		}
	}
}

func demoFile(urls map[string]string) *importers.ParsedFile {
	pf := &importers.ParsedFile{}
	for _, name := range []string{"Good Lift", "Bad Lift", "No Link"} {
		ex := importers.ParsedExercise{Name: name}
		if link, ok := urls[name]; ok {
			ex.DemoURL = &link
		}
		pf.Exercises = append(pf.Exercises, ex)
	}
	return pf
}

func storedLinks(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	rows, err := ListExercises(context.Background(), db, "")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range rows {
		out[e.Name] = e.DemoURL.String
	}
	return out
}

func TestImports_DropBadDemoURLAndKeepTheExercise(t *testing.T) {
	pf := demoFile(map[string]string{
		"Good Lift": "https://youtu.be/AAAAAAAAAA1?t=1m15s",
		"Bad Lift":  "javascript:alert(1)",
	})
	warnings := ValidateImportData(pf)
	if len(warnings) != 1 || warnings[0].Entity != "exercise" || warnings[0].Field != "demo_url" || !strings.Contains(warnings[0].Message, "Bad Lift") {
		t.Fatalf("warnings = %+v", warnings)
	}
	for name, run := range map[string]func(*testing.T) map[string]string{
		"workout": func(t *testing.T) map[string]string {
			db := testDB(t)
			athlete, err := CreateAthlete(context.Background(), db, "Athlete", "", "", "", "", "", "", sql.NullInt64{}, true)
			if err != nil {
				t.Fatal(err)
			}
			ms := &importers.MappingState{Format: importers.FormatRepLogJSON, Parsed: pf, Exercises: importers.BuildExerciseMappings(pf.Exercises, nil)}
			if _, err := ExecuteImport(context.Background(), db, athlete.ID, 0, ms); err != nil {
				t.Fatal(err)
			}
			return storedLinks(t, db)
		},
		"catalog": func(t *testing.T) map[string]string {
			db := testDB(t)
			ms := &importers.MappingState{Format: importers.FormatCatalogJSON, Parsed: pf, Exercises: importers.BuildExerciseMappings(pf.Exercises, nil)}
			if _, err := ExecuteCatalogImport(context.Background(), db, ms, nil, false); err != nil {
				t.Fatal(err)
			}
			return storedLinks(t, db)
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := run(t)
			want := map[string]string{"Good Lift": "https://www.youtube.com/watch?v=AAAAAAAAAA1&t=75s", "Bad Lift": "", "No Link": ""}
			for lift, link := range want {
				if stored, ok := got[lift]; !ok || stored != link {
					t.Errorf("%s = %q (present %t), want %q", lift, stored, ok, link)
				}
			}
		})
	}
}
