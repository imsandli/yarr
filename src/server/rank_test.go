package server

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nkanaev/yarr/src/storage/model"
)

type testRanker struct{ kicks int }

func (r *testRanker) Kick()       { r.kicks++ }
func (r *testRanker) Status() any { return map[string]any{"enabled": true} }

func TestItemRating(t *testing.T) {
	server := testServer()
	ranker := &testRanker{}
	server.Ranker = ranker
	handler := server.Handler()

	db := server.Storage.GetStorage(nil)
	feed := db.CreateFeed(model.CreateFeedParams{Title: "feed", FeedLink: "http://test.com/feed.xml"})
	db.CreateItems([]model.Item{{GUID: "a", FeedId: feed.Id, Title: "a", Date: time.Now()}})
	id := db.ListItems(model.ItemFilter{}, 1, true, false)[0].Id

	rate := func(body string) int {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest("PUT", "/api/items/"+strconv.FormatInt(id, 10)+"/rating", strings.NewReader(body))
		handler.ServeHTTP(recorder, request)
		return recorder.Result().StatusCode
	}
	listed := func() model.Item {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/items", nil))
		var data struct {
			List []model.Item `json:"list"`
		}
		if err := json.NewDecoder(recorder.Body).Decode(&data); err != nil || len(data.List) != 1 {
			t.Fatalf("unexpected item list: %v %v", err, data)
		}
		return data.List[0]
	}

	if item := listed(); item.Rating != 0 || item.Score != nil {
		t.Fatalf("expected an unrated item, got %+v", item)
	}
	if status := rate(`{"rating": -1}`); status != 200 {
		t.Fatalf("expected 200, got %d", status)
	}
	if item := listed(); item.Rating != -1 {
		t.Fatalf("expected a thumb down, got %+v", item)
	}
	if ranker.kicks != 1 {
		t.Fatalf("expected the ranker to be told, got %d", ranker.kicks)
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/items/"+strconv.FormatInt(id, 10), nil))
	var item model.Item
	if err := json.NewDecoder(recorder.Body).Decode(&item); err != nil || item.Rating != -1 {
		t.Fatalf("expected the rating on the item itself: %v %+v", err, item)
	}

	if status := rate(`{"rating": 0}`); status != 200 {
		t.Fatalf("expected 200, got %d", status)
	}
	if item := listed(); item.Rating != 0 {
		t.Fatalf("expected the rating to be gone, got %+v", item)
	}
	if status := rate(`nonsense`); status != 400 {
		t.Fatalf("expected 400, got %d", status)
	}
}

func TestRankerStatusWithoutRanker(t *testing.T) {
	recorder := httptest.NewRecorder()
	testServer().Handler().ServeHTTP(recorder, httptest.NewRequest("GET", "/api/ranker", nil))
	if body := strings.TrimSpace(recorder.Body.String()); body != `{"enabled":false}` {
		t.Fatalf("unexpected status: %s", body)
	}
}
