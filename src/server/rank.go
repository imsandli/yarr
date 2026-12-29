package server

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"

	"github.com/nkanaev/yarr/src/storage"
	"github.com/nkanaev/yarr/src/storage/model"
)

// ItemRanker scores items in the background from the thumb ratings.
type ItemRanker interface {
	// Kick tells the ranker that the ratings changed.
	Kick()
	Status() any
}

type ItemRatingForm struct {
	Rating int `json:"rating"`
}

func (s *Server) rankStore(r *http.Request) storage.RankStore {
	store, _ := s.db(r).(storage.RankStore)
	return store
}

// addItemMarks fills in the rating and the score of the items.
func (s *Server) addItemMarks(r *http.Request, items []model.Item) {
	store := s.rankStore(r)
	if store == nil || len(items) == 0 {
		return
	}
	ids := make([]int64, len(items))
	for i, item := range items {
		ids[i] = item.Id
	}
	marks := store.ItemMarks(ids)
	for i, item := range items {
		if mark, ok := marks[item.Id]; ok {
			items[i].Rating = mark.Rating
			items[i].Score = mark.Score
		}
	}
}

func (s *Server) handleItemRating(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	store := s.rankStore(r)
	if store == nil {
		w.WriteHeader(http.StatusNotImplemented)
		return
	}
	var body ItemRatingForm
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		log.Print(err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !store.SetItemRating(id, body.Rating) {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if s.Ranker != nil {
		s.Ranker.Kick()
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleRanker(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.Ranker == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	writeJSON(w, http.StatusOK, s.Ranker.Status())
}
