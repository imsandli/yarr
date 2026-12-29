package ranker

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nkanaev/yarr/src/storage/model"
	"github.com/nkanaev/yarr/src/storage/sqlite"
)

// fakeEmbedder puts texts about cats and texts about dogs in two corners.
type fakeEmbedder struct {
	calls int
	fail  bool
}

func (e *fakeEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	e.calls++
	if e.fail {
		return nil, errors.New("no embedding server")
	}
	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		v := []float32{0.1, 0.1, float32(len(text)%7) * 0.01}
		if strings.Contains(text, "cat") {
			v[0] = 1
		}
		if strings.Contains(text, "dog") {
			v[1] = 1
		}
		vectors[i] = v
	}
	return vectors, nil
}

type testScope struct {
	db    *sqlite.SQLiteStorage
	items map[string]model.Item
}

func setup(t *testing.T, titles ...string) testScope {
	t.Helper()
	db, err := sqlite.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	feed := db.CreateFeed(model.CreateFeedParams{Title: "feed", FeedLink: "http://test.com/feed.xml"})
	items := make([]model.Item, len(titles))
	for i, title := range titles {
		items[i] = model.Item{
			GUID:    title,
			FeedId:  feed.Id,
			Title:   title,
			Content: "<p>text of <b>" + title + "</b></p>",
			Date:    time.Now().Add(time.Duration(i) * time.Minute),
		}
	}
	db.CreateItems(items)
	scope := testScope{db: db, items: make(map[string]model.Item)}
	for _, item := range db.ListItems(model.ItemFilter{}, 1000, false, false) {
		scope.items[item.GUID] = item
	}
	return scope
}

func (s testScope) marks(t *testing.T) map[string]model.ItemMark {
	t.Helper()
	ids := make([]int64, 0)
	for _, item := range s.items {
		ids = append(ids, item.Id)
	}
	byID := s.db.ItemMarks(ids)
	result := make(map[string]model.ItemMark)
	for guid, item := range s.items {
		result[guid] = byID[item.Id]
	}
	return result
}

func catsAndDogs() []string {
	titles := make([]string, 0)
	for _, n := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
		titles = append(titles, "cat "+n, "dog "+n)
	}
	return titles
}

func TestRankerScoresUnreadItems(t *testing.T) {
	scope := setup(t, catsAndDogs()...)
	for _, n := range []string{"1", "2", "3", "4", "5"} {
		scope.db.SetItemRating(scope.items["cat "+n].Id, 1)
		scope.db.SetItemRating(scope.items["dog "+n].Id, -1)
	}

	r := New(scope.db, &fakeEmbedder{}, "fake")
	if !r.Run(context.Background(), true) {
		t.Fatal("run failed")
	}

	marks := scope.marks(t)
	for _, n := range []string{"6", "7", "8"} {
		cat, dog := marks["cat "+n], marks["dog "+n]
		if cat.Score == nil || dog.Score == nil {
			t.Fatalf("expected unread items to be scored: %v %v", cat, dog)
		}
		if *cat.Score < 0.6 || *dog.Score > 0.4 {
			t.Fatalf("expected cats high and dogs low, got %.2f and %.2f", *cat.Score, *dog.Score)
		}
	}
	if mark := marks["cat 1"]; mark.Rating != 1 {
		t.Fatalf("expected the rating to be kept, got %v", mark)
	}

	status := r.Status().(Status)
	if !status.Trained || status.Up != 5 || status.Down != 5 || status.Embedded != 16 || status.Pending != 0 {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestRankerNeedsRatingsBothWays(t *testing.T) {
	scope := setup(t, catsAndDogs()...)
	for _, n := range []string{"1", "2", "3", "4", "5", "6"} {
		scope.db.SetItemRating(scope.items["cat "+n].Id, 1)
	}
	scope.db.SetItemRating(scope.items["dog 1"].Id, -1)

	r := New(scope.db, &fakeEmbedder{}, "fake")
	r.Run(context.Background(), true)

	for guid, mark := range scope.marks(t) {
		if mark.Score != nil {
			t.Fatalf("expected no scores with one thumb down, %s has %.2f", guid, *mark.Score)
		}
	}
	if status := r.Status().(Status); status.Trained {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestRankerEmbedsOnce(t *testing.T) {
	scope := setup(t, catsAndDogs()...)
	embedder := &fakeEmbedder{}
	r := New(scope.db, embedder, "fake")
	r.Run(context.Background(), false)
	calls := embedder.calls
	if calls == 0 {
		t.Fatal("expected items to be embedded")
	}
	r.Run(context.Background(), false)
	if embedder.calls != calls {
		t.Fatalf("expected no further embedding, got %d calls after %d", embedder.calls, calls)
	}

	// another model: everything is embedded again
	other := &fakeEmbedder{}
	New(scope.db, other, "other").Run(context.Background(), false)
	if other.calls != calls {
		t.Fatalf("expected %d calls for the other model, got %d", calls, other.calls)
	}
}

func TestRankerSkipsReadItems(t *testing.T) {
	scope := setup(t, "cat 1", "dog 1")
	read := model.READ
	scope.db.UpdateItem(scope.items["dog 1"].Id, model.UpdateItemParams{Status: &read})

	r := New(scope.db, &fakeEmbedder{}, "fake")
	r.Run(context.Background(), false)
	if status := r.Status().(Status); status.Embedded != 1 {
		t.Fatalf("expected only the unread item to be embedded: %+v", status)
	}
}

func TestRankerKeepsRatingsOfDeletedItems(t *testing.T) {
	scope := setup(t, catsAndDogs()...)
	for _, n := range []string{"1", "2", "3", "4", "5"} {
		scope.db.SetItemRating(scope.items["cat "+n].Id, 1)
		scope.db.SetItemRating(scope.items["dog "+n].Id, -1)
	}
	r := New(scope.db, &fakeEmbedder{}, "fake")
	r.Run(context.Background(), true)

	scope.db.DeleteFeed(scope.items["cat 1"].FeedId)
	r.Run(context.Background(), true)

	status := r.Status().(Status)
	if status.Up != 5 || status.Down != 5 || status.Embedded != 10 {
		t.Fatalf("expected the rated items to survive and the rest to be pruned: %+v", status)
	}
	if len(scope.db.RankTrainingSet("fake")) != 10 {
		t.Fatal("expected the training set to survive")
	}
}

func TestRankerReportsEmbeddingErrors(t *testing.T) {
	scope := setup(t, "cat 1")
	r := New(scope.db, &fakeEmbedder{fail: true}, "fake")
	if r.Run(context.Background(), true) {
		t.Fatal("expected the run to fail")
	}
	if status := r.Status().(Status); status.LastError == "" {
		t.Fatalf("expected an error in the status: %+v", status)
	}
}

func TestRatingToggle(t *testing.T) {
	scope := setup(t, "cat 1")
	id := scope.items["cat 1"].Id
	scope.db.SetItemRating(id, -1)
	if mark := scope.db.ItemMarks([]int64{id})[id]; mark.Rating != -1 {
		t.Fatalf("expected a thumb down, got %+v", mark)
	}
	scope.db.SetItemRating(id, 0)
	if mark := scope.db.ItemMarks([]int64{id})[id]; mark.Rating != 0 {
		t.Fatalf("expected no rating, got %+v", mark)
	}
	if !scope.db.SetItemRating(id+1000, 1) {
		t.Fatal("rating an unknown item must not fail")
	}
	if len(scope.db.ItemMarks([]int64{id + 1000})) != 0 {
		t.Fatal("an unknown item must not get a rating")
	}
}
