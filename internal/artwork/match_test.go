package artwork

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestMatchSteamItemEditionsAndSubtitles(t *testing.T) {
	cases := []struct {
		name  string
		title string
		items []steamItem
		want  int
	}{
		{
			name:  "anniversary edition",
			title: "Age of Empires IV",
			items: []steamItem{{ID: 1, Name: "Age of Empires IV: Raiders of the North"}, {ID: 2, Name: "Age of Empires IV: Anniversary Edition"}},
			want:  2,
		},
		{
			name:  "game of the year edition",
			title: "Control",
			items: []steamItem{{ID: 3, Name: "Control Ultimate Edition"}, {ID: 4, Name: "Control Game of the Year Edition"}},
			want:  3,
		},
		{
			name:  "skips demo and soundtrack",
			title: "3 Minutes to Midnight",
			items: []steamItem{{ID: 5, Name: "3 Minutes to Midnight Demo"}, {ID: 6, Name: "3 Minutes to Midnight Soundtrack"}, {ID: 7, Name: "3 Minutes to Midnight® - A Comedy Graphic Adventure"}},
			want:  7,
		},
		{
			name:  "separated subtitle accepted",
			title: "Foo Bar",
			items: []steamItem{{ID: 8, Name: "Foo Bar: The Adventure"}},
			want:  8,
		},
		{
			name:  "sequel number rejected",
			title: "Hades",
			items: []steamItem{{ID: 9, Name: "Hades II"}},
			want:  0,
		},
		{
			name:  "roman numeral sequel rejected after prefix",
			title: "Hades",
			items: []steamItem{{ID: 10, Name: "Hades II: Underworld"}},
			want:  0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := matchSteamItem(tc.items, tc.title)
			if tc.want == 0 {
				if ok {
					t.Fatalf("matched %+v, want no match", got)
				}
				return
			}
			if !ok || got.ID != tc.want {
				t.Fatalf("matched %+v (%v), want id %d", got, ok, tc.want)
			}
		})
	}
}

func TestQueryTitlesStripsEditionsAndSubtitles(t *testing.T) {
	got := queryTitles("3 Minutes to Midnight – A Comedy Graphic Adventure")
	want := []string{"3 Minutes to Midnight", "3 Minutes to Midnight – A Comedy Graphic Adventure"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("queryTitles = %q, want %q", got, want)
	}
	got = queryTitles("Age of Empires IV: Anniversary Edition")
	if len(got) == 0 || got[0] != "Age of Empires IV" {
		t.Fatalf("queryTitles edition = %q", got)
	}
}

// CoverURLs queries with the base title first, so a long release title still
// finds Steam's shorter store title.
func TestCoverURLsQueriesBaseTitle(t *testing.T) {
	var terms []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		term := r.URL.Query().Get("term")
		terms = append(terms, term)
		if term == "3 Minutes to Midnight" {
			w.Write([]byte(`{"total":2,"items":[
				{"id":10,"name":"3 Minutes to Midnight Demo"},
				{"id":832500,"name":"3 Minutes to Midnight® - A Comedy Graphic Adventure"}
			]}`))
			return
		}
		w.Write([]byte(`{"total":0,"items":[]}`))
	}))
	defer srv.Close()

	s := New("")
	s.steamBase = srv.URL
	urls, err := s.CoverURLs(context.Background(), "3 Minutes to Midnight – A Comedy Graphic Adventure")
	if err != nil {
		t.Fatal(err)
	}
	if len(terms) == 0 || terms[0] != "3 Minutes to Midnight" {
		t.Fatalf("search terms = %q", terms)
	}
	if len(urls) != 2 || !strings.Contains(urls[0], "/832500/library_600x900.jpg") {
		t.Fatalf("urls = %q", urls)
	}
}
